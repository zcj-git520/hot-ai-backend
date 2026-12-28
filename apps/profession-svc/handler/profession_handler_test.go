package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/service"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func normalizeSQL(s string) string {
	s = strings.ReplaceAll(s, "`", "")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return strings.Join(strings.Fields(s), " ")
}

func sameSQLMatcher() sqlmock.QueryMatcher {
	return sqlmock.QueryMatcherFunc(func(expectedSQL, actualSQL string) error {
		exp := normalizeSQL(expectedSQL)
		act := normalizeSQL(actualSQL)
		if exp == act {
			return nil
		}
		if re, err := regexp.Compile(exp); err == nil && re.MatchString(act) {
			return nil
		}
		return fmt.Errorf("SQL 不匹配:\n expected: %s\n   actual: %s", exp, act)
	})
}

func newHttptestMockDB(t *testing.T) sqlmock.Sqlmock {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sameSQLMatcher()))
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		SkipDefaultTransaction: true,
		Logger:                 logger.Discard,
	})
	if err != nil {
		t.Fatalf("创建 gorm 连接失败: %v", err)
	}
	old := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = old
		_ = sqlDB.Close()
	})
	return mock
}

var testTime = time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local)

const (
	professionSelectSQL = "SELECT * FROM professions WHERE id = ? AND status = ? ORDER BY professions.id LIMIT 1"
	adviceSelectSQL     = "SELECT id, profession_id, transition_paths, recommended_skills, recommended_paths, related_articles, advice_summary, created_at, updated_at FROM profession_transition_advice WHERE profession_id = ? ORDER BY profession_transition_advice.id LIMIT 1"
	professionCardsSQL  = "SELECT tools.slug, tools.name, COALESCE(tools.icon, '') AS icon, COALESCE(tools.pricing_model, '') AS pricing_model, profession_tool_relation.reason " +
		"FROM profession_tool_relation JOIN tools ON tools.id = profession_tool_relation.tool_id " +
		"WHERE profession_tool_relation.profession_id = ? AND (tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL) " +
		"ORDER BY profession_tool_relation.sort_order ASC, profession_tool_relation.tool_id ASC"
)

func professionRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "name", "slug", "icon", "category_id", "description", "risk_level", "risk_score",
		"automation_rate", "status", "sort_order", "published_at", "created_at", "updated_at", "access_level",
	}).AddRow(
		5, "数据分析师", "analyst", "📈", 0, "职业描述", "medium", 50,
		55, 1, 5, testTime, testTime, testTime, 0,
	)
}

func professionCardsRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"slug", "name", "icon", "pricing_model", "reason"}).
		AddRow("chatgpt", "ChatGPT", "🤖", "freemium", "数据分析 · 用自然语言问数据、写结论").
		AddRow("claude", "Claude", "🧠", "freemium", "数据分析 · 长报告与多表材料分析").
		AddRow("microsoft-365", "Microsoft 365 Copilot", "📊", "paid", "数据分析 · Excel 里的 AI 助手")
}

// expectProfessionDetailQueries 职业详情既有查询（GetByID + fillProfessionData + IncrementViewCount）。
// cards 传 nil 表示用默认 3 条卡片行。
func expectProfessionDetailQueries(mock sqlmock.Sqlmock, cards *sqlmock.Rows) {
	mock.ExpectQuery(professionSelectSQL).
		WithArgs(uint(5), 1).
		WillReturnRows(professionRows())
	mock.ExpectQuery("SELECT * FROM profession_impact_analysis WHERE profession_id = ? ORDER BY profession_impact_analysis.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(adviceSelectSQL).
		WithArgs(uint(5)).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "profession_id", "transition_paths", "recommended_skills",
			"recommended_paths", "related_articles", "advice_summary", "created_at", "updated_at",
		}).AddRow(5, 5, `["a"]`, `["b"]`, nil, nil, "转型建议摘要", testTime, testTime))
	// fillTransitionAdviceTools：紧跟在 GetTransitionAdvice 之后（先于 GetMarketData）
	if cards == nil {
		cards = professionCardsRows()
	}
	mock.ExpectQuery(professionCardsSQL).WithArgs(uint(5)).WillReturnRows(cards)
	mock.ExpectQuery("SELECT * FROM profession_market_data WHERE profession_id = ? ORDER BY profession_market_data.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec("UPDATE professions SET view_count=\\(view_count \\+ 1\\) WHERE id = \\?").
		WithArgs(uint(5)).
		WillReturnResult(sqlmock.NewResult(0, 1))
}

func doProfessionRequest(t *testing.T, h http.HandlerFunc, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(""))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

type adviceEnvelope struct {
	Code int `json:"code"`
	Data struct {
		TransitionAdvice struct {
			RecommendedTools     []string `json:"recommended_tools"`
			RecommendedToolCards []struct {
				Slug         string `json:"slug"`
				Name         string `json:"name"`
				Icon         string `json:"icon"`
				PricingModel string `json:"pricing_model"`
				Reason       string `json:"reason"`
			} `json:"recommended_tool_cards"`
			AdviceSummary string `json:"advice_summary"`
		} `json:"transition_advice"`
	} `json:"data"`
}

// TestGetProfessionByIDToolCards GET /api/professions/:id：transition_advice 内
// recommended_tools 保持 string[]（slug，从关系表派生）+ 新增 recommended_tool_cards。
func TestGetProfessionByIDToolCards(t *testing.T) {
	t.Run("派生 tools + cards（顺序与在线过滤走同一查询）", func(t *testing.T) {
		mock := newHttptestMockDB(t)
		handler := NewProfessionHandler(service.NewProfessionService(nil))

		expectProfessionDetailQueries(mock, nil)

		rec := doProfessionRequest(t, handler.GetProfessionByID, http.MethodGet, "/api/professions/5")
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		var env adviceEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("响应不是 JSON: %v (%s)", err, rec.Body.String())
		}
		ta := env.Data.TransitionAdvice
		if len(ta.RecommendedTools) != 3 ||
			ta.RecommendedTools[0] != "chatgpt" || ta.RecommendedTools[1] != "claude" || ta.RecommendedTools[2] != "microsoft-365" {
			t.Errorf("recommended_tools = %v, want [chatgpt claude microsoft-365]", ta.RecommendedTools)
		}
		if len(ta.RecommendedToolCards) != 3 {
			t.Fatalf("len(recommended_tool_cards) = %d, want 3", len(ta.RecommendedToolCards))
		}
		c0 := ta.RecommendedToolCards[0]
		if c0.Slug != "chatgpt" || c0.Name != "ChatGPT" || c0.Icon != "🤖" || c0.PricingModel != "freemium" || c0.Reason == "" {
			t.Errorf("card[0] = %+v", c0)
		}
		if ta.RecommendedToolCards[2].Slug != "microsoft-365" || ta.RecommendedToolCards[2].PricingModel != "paid" {
			t.Errorf("card[2] = %+v", ta.RecommendedToolCards[2])
		}
		// 既有 transition_advice 字段不受影响
		if ta.AdviceSummary != "转型建议摘要" {
			t.Errorf("advice_summary = %q", ta.AdviceSummary)
		}
		// 卡片字段集合固定：slug/name/icon/pricing_model/reason
		var raw struct {
			Data struct {
				TransitionAdvice struct {
					RecommendedToolCards []map[string]interface{} `json:"recommended_tool_cards"`
				} `json:"transition_advice"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("decode raw: %v", err)
		}
		for _, card := range raw.Data.TransitionAdvice.RecommendedToolCards {
			if len(card) != 5 {
				t.Errorf("recommended_tool_cards 项字段 = %v, want 5 个键", card)
			}
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("关系表无数据 → 两字段恒存在为 []（不是 null/缺失）", func(t *testing.T) {
		mock := newHttptestMockDB(t)
		handler := NewProfessionHandler(service.NewProfessionService(nil))

		expectProfessionDetailQueries(mock, sqlmock.NewRows([]string{"slug", "name", "icon", "pricing_model", "reason"}))

		rec := doProfessionRequest(t, handler.GetProfessionByID, http.MethodGet, "/api/professions/5")
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"recommended_tools":[]`) {
			t.Errorf("recommended_tools 应为 []: %s", body)
		}
		if !strings.Contains(body, `"recommended_tool_cards":[]`) {
			t.Errorf("recommended_tool_cards 应为 []: %s", body)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})
}

// TestGetProfessionsListIncludesAdviceTools 列表接口内嵌 transition_advice 也带派生字段。
func TestGetProfessionsListIncludesAdviceTools(t *testing.T) {
	mock := newHttptestMockDB(t)
	handler := NewProfessionHandler(service.NewProfessionService(nil))

	mock.ExpectQuery("SELECT count(*) FROM professions WHERE professions.status = ?").
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery("SELECT * FROM professions WHERE professions.status = ? ORDER BY professions.sort_order ASC, professions.risk_score DESC LIMIT 12").
		WithArgs(1).
		WillReturnRows(professionRows())
	mock.ExpectQuery("SELECT * FROM profession_impact_analysis WHERE profession_id = ? ORDER BY profession_impact_analysis.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(adviceSelectSQL).
		WithArgs(uint(5)).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "profession_id", "transition_paths", "recommended_skills",
			"recommended_paths", "related_articles", "advice_summary", "created_at", "updated_at",
		}).AddRow(5, 5, `["a"]`, `["b"]`, nil, nil, "转型建议摘要", testTime, testTime))
	mock.ExpectQuery(professionCardsSQL).WithArgs(uint(5)).WillReturnRows(professionCardsRows())
	mock.ExpectQuery("SELECT * FROM profession_market_data WHERE profession_id = ? ORDER BY profession_market_data.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	rec := doProfessionRequest(t, handler.GetProfessions, http.MethodGet, "/api/professions?page=1&page_size=12")
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			Professions []struct {
				TransitionAdvice struct {
					RecommendedTools     []string `json:"recommended_tools"`
					RecommendedToolCards []struct {
						Slug string `json:"slug"`
					} `json:"recommended_tool_cards"`
				} `json:"transition_advice"`
			} `json:"professions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if len(env.Data.Professions) != 1 {
		t.Fatalf("len(professions) = %d, want 1", len(env.Data.Professions))
	}
	ta := env.Data.Professions[0].TransitionAdvice
	if len(ta.RecommendedTools) != 3 || ta.RecommendedTools[0] != "chatgpt" {
		t.Errorf("list recommended_tools = %v", ta.RecommendedTools)
	}
	if len(ta.RecommendedToolCards) != 3 || ta.RecommendedToolCards[0].Slug != "chatgpt" {
		t.Errorf("list recommended_tool_cards = %+v", ta.RecommendedToolCards)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestAdviceWithoutRowKeepsExistingBehavior 没有 transition_advice 行的职业保持原行为（不合成 advice 键）。
func TestAdviceWithoutRowKeepsExistingBehavior(t *testing.T) {
	mock := newHttptestMockDB(t)
	handler := NewProfessionHandler(service.NewProfessionService(nil))

	mock.ExpectQuery(professionSelectSQL).
		WithArgs(uint(5), 1).
		WillReturnRows(professionRows())
	mock.ExpectQuery("SELECT * FROM profession_impact_analysis WHERE profession_id = ? ORDER BY profession_impact_analysis.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	// 无 advice 行
	mock.ExpectQuery(adviceSelectSQL).
		WithArgs(uint(5)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT * FROM profession_market_data WHERE profession_id = ? ORDER BY profession_market_data.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec("UPDATE professions SET view_count=\\(view_count \\+ 1\\) WHERE id = \\?").
		WithArgs(uint(5)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	rec := doProfessionRequest(t, handler.GetProfessionByID, http.MethodGet, "/api/professions/5")
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"transition_advice"`) {
		t.Errorf("无 advice 行时应保持原行为（不输出 transition_advice）: %s", rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}
