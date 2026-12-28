package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/models"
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

// sameSQLMatcher 去反引号/折叠空白后精确比对；带正则元字符的期望语句（如 .*）回退按正则匹配。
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

const relatedToolsSQL = "SELECT tools.id, tools.name, tools.slug, COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description " +
	"FROM article_tool_relation JOIN tools ON tools.id = article_tool_relation.tool_id " +
	"WHERE article_tool_relation.article_id = ? AND (tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL) " +
	"ORDER BY article_tool_relation.score DESC, article_tool_relation.tool_id ASC LIMIT 3"

// expectArticleDetailQueries 文章详情既有查询（GetByID + fillArticleData + IncrementViewCount）。
func expectArticleDetailQueries(mock sqlmock.Sqlmock, articleID uint) {
	mock.ExpectQuery("SELECT * FROM articles WHERE id = ? ORDER BY articles.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "summary", "content", "source_id", "category_id",
			"published_at", "status", "access_level", "created_at", "updated_at",
		}).AddRow(articleID, "测试文章", "摘要", "正文内容", 1, 1, testTime, 1, 0, testTime, testTime))
	// fillArticleData：来源 / 分类 / 标签 / 统计
	mock.ExpectQuery("SELECT * FROM sources WHERE id = ? ORDER BY sources.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT * FROM categories WHERE id = ? ORDER BY categories.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT * FROM article_tag_relation WHERE article_id = ?").
		WillReturnRows(sqlmock.NewRows([]string{"article_id", "tag_id", "created_at"}))
	mock.ExpectQuery("SELECT * FROM article_stats WHERE article_id = ? ORDER BY article_stats.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	// IncrementViewCount：统计不存在 → 新建
	mock.ExpectQuery("SELECT * FROM article_stats WHERE article_id = ? ORDER BY article_stats.id LIMIT 1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec("INSERT INTO article_stats").
		WillReturnResult(sqlmock.NewResult(1, 1))
}

func doArticleRequest(t *testing.T, h http.HandlerFunc, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, io.NopCloser(strings.NewReader("")))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

// TestGetArticleByIDRelatedTools GET /api/articles/:id 新增 related_tools：
// [{id,name,slug,icon,description}]，最多 3 条、仅在线工具、按 score DESC, tool_id ASC，键恒存在可为 []。
func TestGetArticleByIDRelatedTools(t *testing.T) {
	t.Run("返回 related_tools（最多 3 条，顺序/字段正确）", func(t *testing.T) {
		mock := newHttptestMockDB(t)
		handler := NewArticleHandler(service.NewArticleService(nil))

		expectArticleDetailQueries(mock, 10)
		mock.ExpectQuery(relatedToolsSQL).
			WithArgs(uint(10)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description"}).
				AddRow(1, "ChatGPT", "chatgpt", "🤖", "OpenAI 的模型").
				AddRow(2, "Claude", "claude", "🧠", "Anthropic 的模型").
				AddRow(7, "Midjourney", "midjourney", "🎨", "图像生成"))

		rec := doArticleRequest(t, handler.GetArticleByID, http.MethodGet, "/api/articles/10")
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Code int                        `json:"code"`
			Data map[string]json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("响应不是 JSON: %v (%s)", err, rec.Body.String())
		}
		if env.Code != 200 {
			t.Fatalf("code = %d", env.Code)
		}
		// 既有字段仍在
		if string(env.Data["title"]) != `"测试文章"` {
			t.Errorf("title = %s", env.Data["title"])
		}
		if _, ok := env.Data["is_locked"]; !ok {
			t.Errorf("缺少 is_locked 字段")
		}
		// related_tools 键恒存在 + 形状
		raw, ok := env.Data["related_tools"]
		if !ok {
			t.Fatalf("响应缺少 related_tools 键: %s", rec.Body.String())
		}
		var tools []map[string]interface{}
		if err := json.Unmarshal(raw, &tools); err != nil {
			t.Fatalf("related_tools 不是数组: %v (%s)", err, raw)
		}
		if len(tools) != 3 {
			t.Fatalf("len(related_tools) = %d, want 3", len(tools))
		}
		wantKeys := []string{"id", "name", "slug", "icon", "description"}
		for _, tool := range tools {
			if len(tool) != len(wantKeys) {
				t.Errorf("related_tools 项字段数 = %d, want %d: %v", len(tool), len(wantKeys), tool)
			}
			for _, k := range wantKeys {
				if _, ok := tool[k]; !ok {
					t.Errorf("related_tools 项缺少字段 %q: %v", k, tool)
				}
			}
		}
		if tools[0]["slug"] != "chatgpt" || tools[0]["name"] != "ChatGPT" || tools[0]["icon"] != "🤖" {
			t.Errorf("related_tools[0] = %v", tools[0])
		}
		if tools[2]["slug"] != "midjourney" {
			t.Errorf("related_tools[2] = %v", tools[2])
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("无关联/全被在线过滤 → related_tools 为 []（不是 null，键仍存在）", func(t *testing.T) {
		mock := newHttptestMockDB(t)
		handler := NewArticleHandler(service.NewArticleService(nil))

		expectArticleDetailQueries(mock, 11)
		mock.ExpectQuery(relatedToolsSQL).
			WithArgs(uint(11)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description"}))

		rec := doArticleRequest(t, handler.GetArticleByID, http.MethodGet, "/api/articles/11")
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"related_tools":[]`) {
			t.Errorf("related_tools 应为 [] 且键存在: %s", rec.Body.String())
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("关联查询失败降级为 []（不 500）", func(t *testing.T) {
		mock := newHttptestMockDB(t)
		handler := NewArticleHandler(service.NewArticleService(nil))

		expectArticleDetailQueries(mock, 12)
		mock.ExpectQuery(relatedToolsSQL).
			WithArgs(uint(12)).
			WillReturnError(fmt.Errorf("table article_tool_relation doesn't exist"))

		rec := doArticleRequest(t, handler.GetArticleByID, http.MethodGet, "/api/articles/12")
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP status = %d, want 200 (detail 不应因 related_tools 失败而 500)", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"related_tools":[]`) {
			t.Errorf("降级后 related_tools 应为 []: %s", rec.Body.String())
		}
	})
}

// TestArticleListViewHasNoRelatedTools 文章列表响应不变（列表项不带 related_tools；detail 才带）。
func TestArticleListViewHasNoRelatedTools(t *testing.T) {
	articles := []models.Article{{ID: 1, Title: "t", AccessLevel: 0}}
	b, err := json.Marshal(service.ToViewList(articles, 0))
	if err != nil {
		t.Fatalf("marshal list: %v", err)
	}
	if strings.Contains(string(b), "related_tools") {
		t.Errorf("文章列表项不应含 related_tools: %s", b)
	}

	// 详情视图恒带 related_tools（空时为 []）
	detail := &service.ArticleDetailView{
		ArticleView:  service.ToView(&models.Article{ID: 1, Title: "t"}, 0),
		RelatedTools: []models.ArticleRelatedTool{},
	}
	db, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("marshal detail: %v", err)
	}
	if !strings.Contains(string(db), `"related_tools":[]`) {
		t.Errorf("详情应含 related_tools:[]: %s", db)
	}
}
