package repository

import (
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

const onlineWhereSQL = "tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL"

// TestGetArticleRelatedTools 文章 → 在线工具：过滤/排序/LIMIT 3/行映射/空结果非 nil。
func TestGetArticleRelatedTools(t *testing.T) {
	t.Run("返回行并按接口形状映射", func(t *testing.T) {
		mock := useMockDB(t)
		sql := "SELECT tools.id, tools.name, tools.slug, COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description " +
			"FROM `article_tool_relation` JOIN tools ON tools.id = article_tool_relation.tool_id " +
			"WHERE article_tool_relation.article_id = ? AND (" + onlineWhereSQL + ") " +
			"ORDER BY article_tool_relation.score DESC, article_tool_relation.tool_id ASC LIMIT 3"
		mock.ExpectQuery(regexp.QuoteMeta(sql)).
			WithArgs(uint(30519)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description"}).
				AddRow(1, "ChatGPT", "chatgpt", "🤖", "OpenAI 的模型").
				AddRow(2, "Claude", "claude", "🧠", "Anthropic 的模型"))

		tools, err := GetArticleRelatedTools(30519, 3)
		if err != nil {
			t.Fatalf("GetArticleRelatedTools: %v", err)
		}
		if len(tools) != 2 {
			t.Fatalf("len = %d, want 2", len(tools))
		}
		if tools[0].ID != 1 || tools[0].Name != "ChatGPT" || tools[0].Slug != "chatgpt" || tools[0].Icon != "🤖" || tools[0].Description != "OpenAI 的模型" {
			t.Errorf("第一行映射不符: %+v", tools[0])
		}
		if tools[1].Slug != "claude" {
			t.Errorf("第二行 = %+v", tools[1])
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("空结果返回非 nil 空切片", func(t *testing.T) {
		mock := useMockDB(t)
		sql := "SELECT tools.id, tools.name, tools.slug, COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description " +
			"FROM `article_tool_relation` JOIN tools ON tools.id = article_tool_relation.tool_id " +
			"WHERE article_tool_relation.article_id = ? AND (" + onlineWhereSQL + ") " +
			"ORDER BY article_tool_relation.score DESC, article_tool_relation.tool_id ASC LIMIT 3"
		mock.ExpectQuery(regexp.QuoteMeta(sql)).
			WithArgs(uint(1)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description"}))

		tools, err := GetArticleRelatedTools(1, 3)
		if err != nil {
			t.Fatalf("GetArticleRelatedTools: %v", err)
		}
		if tools == nil || len(tools) != 0 {
			t.Errorf("期望非 nil 空切片，实际 %#v", tools)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("limit<=0 不限条数（不带 LIMIT）", func(t *testing.T) {
		mock := useMockDB(t)
		sql := "SELECT tools.id, tools.name, tools.slug, COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description " +
			"FROM `article_tool_relation` JOIN tools ON tools.id = article_tool_relation.tool_id " +
			"WHERE article_tool_relation.article_id = ? AND (" + onlineWhereSQL + ") " +
			"ORDER BY article_tool_relation.score DESC, article_tool_relation.tool_id ASC"
		mock.ExpectQuery(regexp.QuoteMeta(sql)).
			WithArgs(uint(1)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description"}))

		if _, err := GetArticleRelatedTools(1, 0); err != nil {
			t.Fatalf("GetArticleRelatedTools: %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})
}

// TestGetProfessionToolCards 职业 → 在线工具卡：排序/在线过滤/行映射/空结果非 nil。
func TestGetProfessionToolCards(t *testing.T) {
	mock := useMockDB(t)
	sql := "SELECT tools.slug, tools.name, COALESCE(tools.icon, '') AS icon, COALESCE(tools.pricing_model, '') AS pricing_model, profession_tool_relation.reason " +
		"FROM `profession_tool_relation` JOIN tools ON tools.id = profession_tool_relation.tool_id " +
		"WHERE profession_tool_relation.profession_id = ? AND (" + onlineWhereSQL + ") " +
		"ORDER BY profession_tool_relation.sort_order ASC, profession_tool_relation.tool_id ASC"
	mock.ExpectQuery(regexp.QuoteMeta(sql)).
		WithArgs(5).
		WillReturnRows(sqlmock.NewRows([]string{"slug", "name", "icon", "pricing_model", "reason"}).
			AddRow("chatgpt", "ChatGPT", "🤖", "freemium", "数据分析 · 用自然语言问数据").
			AddRow("claude", "Claude", "🧠", "freemium", "数据分析 · 长报告分析"))

	cards, err := GetProfessionToolCards(5)
	if err != nil {
		t.Fatalf("GetProfessionToolCards: %v", err)
	}
	if len(cards) != 2 {
		t.Fatalf("len = %d, want 2", len(cards))
	}
	if cards[0].Slug != "chatgpt" || cards[0].PricingModel != "freemium" || cards[0].Reason == "" {
		t.Errorf("card[0] = %+v", cards[0])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}

	// 空结果非 nil
	mock2 := useMockDB(t)
	mock2.ExpectQuery(regexp.QuoteMeta(sql)).
		WithArgs(6).
		WillReturnRows(sqlmock.NewRows([]string{"slug", "name", "icon", "pricing_model", "reason"}))
	empty, err := GetProfessionToolCards(6)
	if err != nil {
		t.Fatalf("GetProfessionToolCards(empty): %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Errorf("期望非 nil 空切片，实际 %#v", empty)
	}
}

// TestGetPathTools 单组（路径级 chapter_id=0 / 章节级）：过滤/排序/行映射。
func TestGetPathTools(t *testing.T) {
	mock := useMockDB(t)
	sql := "SELECT tools.id, tools.name, tools.slug, COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description, path_tool_relation.note, path_tool_relation.sort_order " +
		"FROM `path_tool_relation` JOIN tools ON tools.id = path_tool_relation.tool_id " +
		"WHERE (path_tool_relation.path_id = ? AND path_tool_relation.chapter_id = ?) AND (" + onlineWhereSQL + ") " +
		"ORDER BY path_tool_relation.sort_order ASC, path_tool_relation.tool_id ASC"
	mock.ExpectQuery(regexp.QuoteMeta(sql)).
		WithArgs(uint(1), uint(4)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "note", "sort_order"}).
			AddRow(1, "ChatGPT", "chatgpt", "🤖", "OpenAI 的模型", "ChatGPT 实战应用主用工具", 4))

	tools, err := GetPathTools(1, 4)
	if err != nil {
		t.Fatalf("GetPathTools: %v", err)
	}
	if len(tools) != 1 || tools[0].ID != 1 || tools[0].Note != "ChatGPT 实战应用主用工具" || tools[0].SortOrder != 4 {
		t.Errorf("tools = %+v", tools)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}

	// 路径级哨兵 chapter_id=0
	mock2 := useMockDB(t)
	mock2.ExpectQuery(regexp.QuoteMeta(sql)).
		WithArgs(uint(1), uint(0)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "note", "sort_order"}))
	tools2, err := GetPathTools(1, 0)
	if err != nil {
		t.Fatalf("GetPathTools(0): %v", err)
	}
	if tools2 == nil || len(tools2) != 0 {
		t.Errorf("期望非 nil 空切片，实际 %#v", tools2)
	}
}

// TestGetPathToolsBatch 批量取多章节（含 0 哨兵）：每个请求的 chapter_id 都有条目且非 nil。
func TestGetPathToolsBatch(t *testing.T) {
	mock := useMockDB(t)
	sql := "SELECT path_tool_relation.chapter_id, tools.id, tools.name, tools.slug, COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description, path_tool_relation.note, path_tool_relation.sort_order " +
		"FROM `path_tool_relation` JOIN tools ON tools.id = path_tool_relation.tool_id " +
		"WHERE path_tool_relation.path_id = ? AND path_tool_relation.chapter_id IN (?,?,?) AND (" + onlineWhereSQL + ") " +
		"ORDER BY path_tool_relation.chapter_id ASC, path_tool_relation.sort_order ASC, path_tool_relation.tool_id ASC"
	mock.ExpectQuery(regexp.QuoteMeta(sql)).
		WithArgs(uint(1), uint(0), uint(4), uint(5)).
		WillReturnRows(sqlmock.NewRows([]string{"chapter_id", "id", "name", "slug", "icon", "description", "note", "sort_order"}).
			AddRow(0, 1, "ChatGPT", "chatgpt", "🤖", "d1", "入门必备", 1).
			AddRow(0, 2, "Claude", "claude", "🧠", "d2", "长文本写作", 2).
			AddRow(4, 1, "ChatGPT", "chatgpt", "🤖", "d1", "ChatGPT 实战应用主用工具", 4))

	got, err := GetPathToolsBatch(1, []uint{0, 4, 5})
	if err != nil {
		t.Fatalf("GetPathToolsBatch: %v", err)
	}
	if len(got[0]) != 2 || got[0][0].Slug != "chatgpt" || got[0][1].Slug != "claude" {
		t.Errorf("chapter 0 = %+v", got[0])
	}
	if len(got[4]) != 1 || got[4][0].Note != "ChatGPT 实战应用主用工具" || got[4][0].SortOrder != 4 {
		t.Errorf("chapter 4 = %+v", got[4])
	}
	// 没有数据的章节也要有 []（非 nil）
	v, ok := got[5]
	if !ok || v == nil || len(v) != 0 {
		t.Errorf("chapter 5 应为非 nil 空切片，实际 ok=%v v=%#v", ok, v)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}

	// 空 chapterIDs 不发 SQL
	empty, err := GetPathToolsBatch(1, nil)
	if err != nil {
		t.Fatalf("GetPathToolsBatch(nil): %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("空 chapterIDs 应返回空 map: %#v", empty)
	}
}
