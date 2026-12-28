package handler

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"hot-ai-backend/internal/middleware"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/types"
)

// T29：旧 slug notion-ai-office → 301 /api/tools/notion-ai（查库前返回，不依赖 service/DB）。
func TestToolDetailLegacySlugRedirects301(t *testing.T) {
	h := NewToolServiceHandler(nil) // 301 在查库前返回，svc 为 nil 也能安全触发

	t.Run("last-segment fallback (go-zero 实际取参路径)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/tools/notion-ai-office", nil)
		rec := httptest.NewRecorder()
		h.ToolDetail(rec, req)

		if rec.Code != http.StatusMovedPermanently {
			t.Fatalf("status = %d, want 301; body=%s", rec.Code, rec.Body.String())
		}
		if loc := rec.Header().Get("Location"); loc != "/api/tools/notion-ai" {
			t.Errorf("Location = %q, want /api/tools/notion-ai", loc)
		}
	})

	t.Run("pathvar slug", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/tools/notion-ai-office", nil)
		req = pathvar.WithVars(req, map[string]string{"slug": "notion-ai-office"})
		rec := httptest.NewRecorder()
		h.ToolDetail(rec, req)

		if rec.Code != http.StatusMovedPermanently {
			t.Fatalf("status = %d, want 301; body=%s", rec.Code, rec.Body.String())
		}
		if loc := rec.Header().Get("Location"); loc != "/api/tools/notion-ai" {
			t.Errorf("Location = %q, want /api/tools/notion-ai", loc)
		}
	})
}

// ---------------------------------------------------------------------------
// T5 / T7：GET /api/tools 与 GET /api/tools/categories
// ---------------------------------------------------------------------------

const listSelectColumns = "SELECT tools.id, tools.name, tools.slug, tools.icon, tools.description, " +
	"tools.official_url, tools.documentation_url, tools.pricing, tools.pricing_description, " +
	"tools.category_id, COALESCE(tc.name, '') AS category_name, tools.difficulty, " +
	"tools.rating, tools.review_count, tools.view_count, tools.featured, tools.status, " +
	"tools.external_id, tools.created_by, tools.updated_by, tools.created_at, tools.updated_at, " +
	"tools.deleted_at, tools.is_online, tools.access_level, " +
	"COALESCE(tools.pricing_model, '') AS pricing_model, tools.use_cases, tools.hot_rank, tools.aliases"

const listFromWhere = " FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE " +
	"tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1"

var listRowColumns = []string{
	"id", "name", "slug", "icon", "description", "official_url", "documentation_url", "pricing", "pricing_description",
	"category_id", "category_name", "difficulty", "rating", "review_count", "view_count", "featured", "status",
	"external_id", "created_by", "updated_by", "created_at", "updated_at", "deleted_at", "is_online", "access_level",
	"pricing_model", "use_cases", "hot_rank", "aliases",
}

func newListTestHandler(t *testing.T) (*ToolServiceHandler, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	repo := repository.NewToolRepository(sqlDB)
	return NewToolServiceHandler(service.NewToolService(repo)), mock
}

func listTestToolRow(id int, slug string) []driver.Value {
	now := time.Date(2026, 11, 16, 15, 19, 34, 0, time.UTC)
	return []driver.Value{
		id, "Name-" + slug, slug, "🤖", "desc", "https://o", "https://d", `{"price":"$10"}`, "定价说明",
		1, "写作类", "beginner", 0.0, 0, 0, true, 1,
		nil, "system", nil, now, now, nil, true, 2,
		"freemium", `["文案写作","学习答疑"]`, 19, `["GPT","ChatGPT"]`,
	}
}

func listBaseCountExpect(mock sqlmock.Sqlmock, extraWhere string, args ...driver.Value) {
	q := mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM tools WHERE tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1" + extraWhere)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	if len(args) > 0 {
		q.WithArgs(args...)
	}
}

// expectListTagsAndChips 期望批量 tags / chips 查询（工具 1、2）。
func expectListTagsAndChips(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(regexp.QuoteMeta("SELECT tr.tool_id, tt.name, tt.slug FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id IN (?,?) ORDER BY tr.tool_id ASC, tr.tag_id ASC")).
		WithArgs(uint(1), uint(2)).
		WillReturnRows(sqlmock.NewRows([]string{"tool_id", "name", "slug"}).
			AddRow(1, "大语言模型", "llm").
			AddRow(1, "对话", "chat").
			AddRow(2, "写作", "writing"))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT ptr.tool_id, p.id, p.name, p.slug, p.risk_level, p.risk_score, ptr.scene_label, ptr.reason FROM profession_tool_relation ptr JOIN professions p ON p.id = ptr.profession_id WHERE ptr.tool_id IN (?,?) AND p.status = 1 ORDER BY ptr.tool_id ASC, ptr.sort_order ASC, ptr.id ASC")).
		WithArgs(uint(1), uint(2)).
		WillReturnRows(sqlmock.NewRows([]string{"tool_id", "id", "name", "slug", "risk_level", "risk_score", "scene_label", "reason"}).
			AddRow(1, 1, "设计师", "designer", "high", 75, "设计出图", "r1").
			AddRow(1, 2, "程序员", "programmer", "medium", 55, "日常编码", "r2").
			AddRow(1, 3, "运营专员", "operator", "high", 70, "活动文案", "r3").
			AddRow(1, 4, "产品经理", "pm", "medium", 60, "需求文档", "r4"))
}

func listTwoRows() *sqlmock.Rows {
	return sqlmock.NewRows(listRowColumns).
		AddRow(listTestToolRow(1, "chatgpt")...).
		AddRow(listTestToolRow(2, "claude")...)
}

// 非法参数值 → 400 JSON {code:400, message:"invalid <param> value"}（校验在查库前，svc 为 nil 即可）。
func TestToolListInvalidParams(t *testing.T) {
	types.SetupErrorHandler("tool-svc-test")
	defer httpx.SetErrorHandlerCtx(nil)

	h := NewToolServiceHandler(nil)
	cases := []struct {
		query   string
		message string
	}{
		{"category_id=abc", "invalid category_id value"},
		{"pricing_model=xxx", "invalid pricing_model value"},
		{"is_free=foo", "invalid is_free value"},
		{"difficulty=9", "invalid difficulty value"},
		{"min_rating=abc", "invalid min_rating value"},
		{"min_rating=NaN", "invalid min_rating value"},
		{"sort_by=xxx", "invalid sort_by value"},
		{"order=sideways", "invalid order value"},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/tools?"+tc.query, nil)
			rec := httptest.NewRecorder()
			h.ToolList(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
			var env struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("body not JSON: %v (%s)", err, rec.Body.String())
			}
			if env.Code != 400 || env.Message != tc.message {
				t.Errorf("body = %+v, want code=400 message=%q", env, tc.message)
			}
		})
	}
}

// 匿名成功响应：返回新字段、tags/tag_slugs 按位等长、无 popularity、不含 is_favorited 键；SQL 共 4 条。
func TestToolListAnonymousSuccess(t *testing.T) {
	h, mock := newListTestHandler(t)

	listBaseCountExpect(mock, "")
	mock.ExpectQuery(regexp.QuoteMeta(listSelectColumns+listFromWhere+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs(20, int64(0)).
		WillReturnRows(listTwoRows())
	expectListTagsAndChips(mock)

	// sort_by=popularity 是 hot 的兼容别名
	req := httptest.NewRequest(http.MethodGet, "/api/tools?sort_by=popularity", nil)
	rec := httptest.NewRecorder()
	h.ToolList(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}

	var raw struct {
		Code int `json:"code"`
		Data struct {
			List     []map[string]interface{} `json:"list"`
			Total    int64                    `json:"total"`
			Page     float64                  `json:"page"`
			PageSize float64                  `json:"page_size"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if raw.Code != 200 || raw.Data.Total != 2 || raw.Data.Page != 1 || raw.Data.PageSize != 20 || len(raw.Data.List) != 2 {
		t.Fatalf("unexpected envelope: %s", rec.Body.String())
	}
	item := raw.Data.List[0]
	if _, ok := item["popularity"]; ok {
		t.Errorf("list item must not contain popularity: %v", item)
	}
	if _, ok := item["is_favorited"]; ok {
		t.Errorf("anonymous list item must not contain is_favorited: %v", item)
	}
	for _, key := range []string{"category_name", "pricing_model", "use_cases", "hot_rank", "aliases", "tags", "tag_slugs", "profession_chips"} {
		if _, ok := item[key]; !ok {
			t.Errorf("list item missing %q: %v", key, item)
		}
	}
	tags := item["tags"].([]interface{})
	tagSlugs := item["tag_slugs"].([]interface{})
	if len(tags) != 2 || len(tagSlugs) != 2 || tags[0] != "大语言模型" || tagSlugs[0] != "llm" || tags[1] != "对话" || tagSlugs[1] != "chat" {
		t.Errorf("tags/tag_slugs = %v / %v", tags, tagSlugs)
	}
	if chips := item["profession_chips"].([]interface{}); len(chips) != 3 {
		t.Errorf("profession_chips len = %d, want 3", len(chips))
	}
	if item["category_name"] != "写作类" || item["pricing_model"] != "freemium" || item["hot_rank"] != float64(19) {
		t.Errorf("item fields = %v", item)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 匿名只应发 4 条 SQL（count + list + tags + chips），无 favorites
	}
}

// 登录成功响应：第 5 条 SQL 批量查 favorites，每项带 is_favorited true/false。
func TestToolListLoggedInIsFavorited(t *testing.T) {
	h, mock := newListTestHandler(t)

	listBaseCountExpect(mock, "")
	mock.ExpectQuery(regexp.QuoteMeta(listSelectColumns+listFromWhere+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs(20, int64(0)).
		WillReturnRows(listTwoRows())
	expectListTagsAndChips(mock)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT target_id FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id IN (?,?)")).
		WithArgs("user-1", "1", "2").
		WillReturnRows(sqlmock.NewRows([]string{"target_id"}).AddRow("1"))

	req := httptest.NewRequest(http.MethodGet, "/api/tools", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.CtxUserID, "user-1"))
	rec := httptest.NewRecorder()
	h.ToolList(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}

	var raw struct {
		Data struct {
			List []struct {
				IsFavorited *bool `json:"is_favorited"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(raw.Data.List) != 2 {
		t.Fatalf("list len = %d", len(raw.Data.List))
	}
	if raw.Data.List[0].IsFavorited == nil || !*raw.Data.List[0].IsFavorited {
		t.Errorf("item[0].is_favorited should be true")
	}
	if raw.Data.List[1].IsFavorited == nil || *raw.Data.List[1].IsFavorited {
		t.Errorf("item[1].is_favorited should be false")
	}
	if strings.Contains(rec.Body.String(), `"popularity"`) {
		t.Errorf("response must not contain popularity")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 分页：page 非正/非整回落 1，page_size 非正/非整回落 20、>100 截断 100；响应回显生效值。
func TestToolListPaginationFallbackAndClamp(t *testing.T) {
	cases := []struct {
		name         string
		query        string
		wantPage     float64
		wantPageSize float64
		wantArgSize  int
		wantArgOff   int64
	}{
		{"defaults", "", 1, 20, 20, 0},
		{"invalid fallback", "page=abc&page_size=xyz", 1, 20, 20, 0},
		{"zero/negative fallback", "page=0&page_size=-5", 1, 20, 20, 0},
		{"clamp 500 to 100", "page=2&page_size=500", 2, 100, 100, 100},
		{"valid values", "page=3&page_size=5", 3, 5, 5, 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, mock := newListTestHandler(t)
			listBaseCountExpect(mock, "")
			mock.ExpectQuery(regexp.QuoteMeta(listSelectColumns+listFromWhere+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
				WithArgs(tc.wantArgSize, tc.wantArgOff).
				WillReturnRows(sqlmock.NewRows(listRowColumns))
			req := httptest.NewRequest(http.MethodGet, "/api/tools?"+tc.query, nil)
			rec := httptest.NewRecorder()
			h.ToolList(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
			}
			var raw struct {
				Data struct {
					Page     float64 `json:"page"`
					PageSize float64 `json:"page_size"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if raw.Data.Page != tc.wantPage || raw.Data.PageSize != tc.wantPageSize {
				t.Errorf("echoed page/page_size = %v/%v, want %v/%v", raw.Data.Page, raw.Data.PageSize, tc.wantPage, tc.wantPageSize)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}
}

// is_free 映射 / tag / search / 空筛选 200：SQL 层行为端到端断言（含 400 不出现）。
func TestToolListFiltersEndToEnd(t *testing.T) {
	t.Run("is_free=true -> pricing_model IN (free,freemium)", func(t *testing.T) {
		h, mock := newListTestHandler(t)
		listBaseCountExpect(mock, " AND tools.pricing_model IN ('free','freemium')")
		mock.ExpectQuery(regexp.QuoteMeta(listSelectColumns+listFromWhere+" AND tools.pricing_model IN ('free','freemium') ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
			WithArgs(20, int64(0)).
			WillReturnRows(sqlmock.NewRows(listRowColumns))
		req := httptest.NewRequest(http.MethodGet, "/api/tools?is_free=true", nil)
		rec := httptest.NewRecorder()
		h.ToolList(rec, req)
		if rec.Code != 200 {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})

	t.Run("category_id=7 合法但不存在 -> 200 空列表", func(t *testing.T) {
		h, mock := newListTestHandler(t)
		mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM tools WHERE tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1 AND tools.category_id = ?")).
			WithArgs(int64(7)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectQuery(regexp.QuoteMeta(listSelectColumns+listFromWhere+" AND tools.category_id = ? ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
			WithArgs(int64(7), 20, int64(0)).
			WillReturnRows(sqlmock.NewRows(listRowColumns))
		req := httptest.NewRequest(http.MethodGet, "/api/tools?category_id=7", nil)
		rec := httptest.NewRecorder()
		h.ToolList(rec, req)
		if rec.Code != 200 {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"list":[]`) || !strings.Contains(rec.Body.String(), `"total":0`) {
			t.Errorf("body = %s", rec.Body.String())
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})

	t.Run("category_id=0/-1 合法整数但不存在 -> 200 空列表", func(t *testing.T) {
		for _, tc := range []struct {
			raw   string
			where string
			args  []driver.Value
		}{
			{"0", " AND tools.category_id = ?", []driver.Value{int64(0)}},
			{"-1", " AND 1 = 0", nil},
		} {
			h, mock := newListTestHandler(t)
			countQuery := mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM tools WHERE tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1" + tc.where)).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
			if len(tc.args) > 0 {
				countQuery.WithArgs(tc.args...)
			}
			listArgs := append(append([]driver.Value{}, tc.args...), 20, int64(0))
			mock.ExpectQuery(regexp.QuoteMeta(listSelectColumns + listFromWhere + tc.where + " ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
				WithArgs(listArgs...).
				WillReturnRows(sqlmock.NewRows(listRowColumns))
			req := httptest.NewRequest(http.MethodGet, "/api/tools?category_id="+tc.raw, nil)
			rec := httptest.NewRecorder()
			h.ToolList(rec, req)
			if rec.Code != 200 {
				t.Fatalf("category_id=%s status = %d, body=%s", tc.raw, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"list":[]`) || !strings.Contains(rec.Body.String(), `"total":0`) {
				t.Errorf("category_id=%s body = %s", tc.raw, rec.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		}
	})

	t.Run("tag slug + search + sort_by=name 缺省 asc", func(t *testing.T) {
		h, mock := newListTestHandler(t)
		tagCond := "EXISTS (SELECT 1 FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id AND tt.slug = ?)"
		searchCond := "(tools.name LIKE ? ESCAPE '!' OR tools.description LIKE ? ESCAPE '!' " +
			"OR CONVERT(tools.aliases USING utf8mb4) COLLATE utf8mb4_unicode_ci LIKE ? ESCAPE '!' " +
			"OR EXISTS (SELECT 1 FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id AND (tt.name LIKE ? ESCAPE '!' OR tt.slug LIKE ? ESCAPE '!')))"
		where := " AND " + tagCond + " AND " + searchCond
		mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM tools WHERE tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1"+where)).
			WithArgs("llm", "%GPT%", "%GPT%", "%GPT%", "%GPT%", "%GPT%").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectQuery(regexp.QuoteMeta(listSelectColumns+listFromWhere+where+" ORDER BY tools.name ASC, tools.id DESC LIMIT ? OFFSET ?")).
			WithArgs("llm", "%GPT%", "%GPT%", "%GPT%", "%GPT%", "%GPT%", 20, int64(0)).
			WillReturnRows(sqlmock.NewRows(listRowColumns))
		req := httptest.NewRequest(http.MethodGet, "/api/tools?tag=llm&search=GPT&sort_by=name", nil)
		rec := httptest.NewRecorder()
		h.ToolList(rec, req)
		if rec.Code != 200 {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"list":[]`) {
			t.Errorf("body = %s", rec.Body.String())
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
}

// T7：categories 每项带 tool_count；0 工具的分类由 SQL 的 JOIN 过滤掉（不返回）。
func TestToolCategoriesWithToolCount(t *testing.T) {
	h, mock := newListTestHandler(t)
	expected := "SELECT tc.id, tc.name, tc.slug, tc.icon, tc.description, tc.sort_order, tc.featured, tc.status, tc.created_at, tc.updated_at, tc.deleted_at, COUNT(*) AS tool_count " +
		"FROM tool_categories tc " +
		"JOIN tools t ON t.category_id = tc.id AND t.deleted_at IS NULL AND t.status = 1 AND t.is_online = 1 " +
		"WHERE tc.deleted_at IS NULL AND tc.status = 1 " +
		"GROUP BY tc.id, tc.name, tc.slug, tc.icon, tc.description, tc.sort_order, tc.featured, tc.status, tc.created_at, tc.updated_at, tc.deleted_at " +
		"ORDER BY tc.sort_order"
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "sort_order", "featured", "status", "created_at", "updated_at", "deleted_at", "tool_count"}).
			AddRow(1, "写作类", "writing", "✍️", "desc", 1, true, 1, now, now, nil, 6).
			AddRow(2, "图像类", "image", "🎨", "desc", 2, true, 1, now, now, nil, 4).
			AddRow(3, "视频类", "video", "🎬", "desc", 3, true, 1, now, now, nil, 3).
			AddRow(4, "音频类", "audio", "🔊", "desc", 4, true, 1, now, now, nil, 2).
			AddRow(5, "代码类", "code", "💻", "desc", 5, true, 1, now, now, nil, 3).
			AddRow(6, "办公类", "office", "📊", "desc", 6, true, 1, now, now, nil, 1))

	req := httptest.NewRequest(http.MethodGet, "/api/tools/categories", nil)
	rec := httptest.NewRecorder()
	h.ToolCategories(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Code int `json:"code"`
		Data []struct {
			ID        uint   `json:"id"`
			Name      string `json:"name"`
			Slug      string `json:"slug"`
			ToolCount int64  `json:"tool_count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if raw.Code != 200 || len(raw.Data) != 6 {
		t.Fatalf("categories len = %d, want 6（0 工具分类不返回）: %s", len(raw.Data), rec.Body.String())
	}
	wantCounts := map[string]int64{"writing": 6, "image": 4, "video": 3, "audio": 2, "code": 3, "office": 1}
	for _, c := range raw.Data {
		if wantCounts[c.Slug] != c.ToolCount {
			t.Errorf("category %s tool_count = %d, want %d", c.Slug, c.ToolCount, wantCounts[c.Slug])
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

var _ = sql.ErrNoRows

// ---------------------------------------------------------------------------
// T6：GET /api/tools/:slug 与 GET /api/tools/id/:id 详情重做
// ---------------------------------------------------------------------------

const detailTagNamesExpr = "(SELECT GROUP_CONCAT(tt.name ORDER BY tr.tag_id ASC SEPARATOR '\\t') " +
	"FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id)"

const detailTagSlugsExpr = "(SELECT GROUP_CONCAT(tt.slug ORDER BY tr.tag_id ASC SEPARATOR '\\t') " +
	"FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id)"

const detailSelectColumns = listSelectColumns + ", " +
	detailTagNamesExpr + " AS tag_names, " + detailTagSlugsExpr + " AS tag_slugs"

const detailActiveWhere = "tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL"
const detailFromSlug = " FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE tools.slug = ? AND " + detailActiveWhere + " LIMIT 1"
const detailFromID = " FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE tools.id = ? AND " + detailActiveWhere + " LIMIT 1"

var detailRowColumns = append(append([]string{}, listRowColumns...), "tag_names", "tag_slugs")

func detailTestRow(id int, slug string) []driver.Value {
	return append(listTestToolRow(id, slug), "大语言模型\t对话", "llm\tchat")
}

func newUnorderedListTestHandler(t *testing.T) (*ToolServiceHandler, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = sqlDB.Close() })
	repo := repository.NewToolRepository(sqlDB)
	return NewToolServiceHandler(service.NewToolService(repo)), mock
}

const (
	hProfSQL = "SELECT p.id, p.name, p.slug, p.risk_level, p.risk_score, ptr.scene_label, ptr.reason " +
		"FROM profession_tool_relation ptr JOIN professions p ON p.id = ptr.profession_id " +
		"WHERE ptr.tool_id = ? AND p.status = 1 ORDER BY ptr.sort_order ASC, ptr.id ASC"
	hArticleSQL = "SELECT a.id, a.title, COALESCE(s.name, '') AS source_name, a.published_at " +
		"FROM article_tool_relation r JOIN articles a ON a.id = r.article_id AND a.status = 1 " +
		"LEFT JOIN sources s ON s.id = a.source_id WHERE r.tool_id = ? " +
		"ORDER BY a.published_at DESC, a.id DESC LIMIT ?"
	hPathSQL = "SELECT pt.chapter_id, pt.id, pt.note, pt.sort_order, " +
		"lp.id AS path_id, lp.title AS path_title, lp.slug AS path_slug, " +
		"pc.id AS chapter_row_id, pc.title AS chapter_title, pc.order_index AS chapter_order_index " +
		"FROM path_tool_relation pt JOIN learning_paths lp ON lp.id = pt.path_id AND lp.status = 1 " +
		"LEFT JOIN path_chapters pc ON pc.id = pt.chapter_id AND pc.status = 1 " +
		"WHERE pt.tool_id = ? ORDER BY pt.sort_order ASC, pt.path_id ASC, pt.chapter_id ASC, pt.id ASC"
	hToolsSQL = "SELECT rt.id, rt.name, rt.slug, COALESCE(rt.icon, '') AS icon, COALESCE(rt.description, '') AS description, " +
		"COALESCE(rt.pricing_model, '') AS pricing_model, r.relation_type, r.note " +
		"FROM tool_relations r JOIN tools rt ON rt.id = r.related_tool_id AND rt.status = 1 AND rt.is_online = 1 AND rt.deleted_at IS NULL " +
		"WHERE r.tool_id = ? ORDER BY r.sort_order ASC, rt.id ASC"
	hFavSQL = "SELECT 1 FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id = ? LIMIT 1"
)

func expectHandlerDetailExtras(mock sqlmock.Sqlmock, toolID uint) {
	mock.ExpectQuery(regexp.QuoteMeta(hProfSQL)).WithArgs(toolID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "risk_level", "risk_score", "scene_label", "reason"}).
			AddRow(1, "设计师", "designer", "high", 75, "设计出图", "r1").
			AddRow(2, "程序员", "programmer", "medium", 55, "日常编码", "r2"))
	mock.ExpectQuery(regexp.QuoteMeta(hArticleSQL)).WithArgs(toolID, 5).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "source_name", "published_at"}).
			AddRow(30519, "OpenAI 发布新模型", "机器之心", time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)))
	mock.ExpectQuery(regexp.QuoteMeta(hPathSQL)).WithArgs(toolID).
		WillReturnRows(sqlmock.NewRows([]string{"chapter_id", "id", "note", "sort_order", "path_id", "path_title", "path_slug", "chapter_row_id", "chapter_title", "chapter_order_index"}).
			AddRow(0, 10, "入门必备", 1, 1, "零基础入门 AI", "ai-basics", nil, nil, nil).
			AddRow(4, 11, "主用工具", 2, 1, "零基础入门 AI", "ai-basics", 4, "第 1 章", 1))
	mock.ExpectQuery(regexp.QuoteMeta(hToolsSQL)).WithArgs(toolID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "pricing_model", "relation_type", "note"}).
			AddRow(2, "Claude", "claude", "🧠", "desc", "freemium", "alternative", "note"))
}

// 匿名详情：200；含新字段与 5 个 related_*（数组）；无 popularity / is_favorited / profession_chips；
// SQL 恰好 5 条（主查询含 tags + 4 关联），且无 view_count UPDATE。
func TestToolDetailAnonymousSuccess(t *testing.T) {
	h, mock := newUnorderedListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(detailSelectColumns + detailFromSlug)).
		WithArgs("chatgpt").
		WillReturnRows(sqlmock.NewRows(detailRowColumns).AddRow(detailTestRow(1, "chatgpt")...))
	expectHandlerDetailExtras(mock, 1)

	req := httptest.NewRequest(http.MethodGet, "/api/tools/chatgpt", nil)
	rec := httptest.NewRecorder()
	h.ToolDetail(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var raw struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if raw.Code != 200 {
		t.Fatalf("code = %d", raw.Code)
	}
	d := raw.Data
	for _, key := range []string{
		"category_name", "pricing_model", "use_cases", "hot_rank", "aliases", "tags", "tag_slugs", "is_online",
		"related_professions", "related_articles", "related_paths", "related_chapters", "related_tools",
	} {
		if _, ok := d[key]; !ok {
			t.Errorf("detail missing %q: %v", key, d)
		}
	}
	for _, forbidden := range []string{"popularity", "is_favorited", "profession_chips"} {
		if _, ok := d[forbidden]; ok {
			t.Errorf("anonymous detail must not contain %q: %v", forbidden, d)
		}
	}
	if d["is_online"] != true || d["category_name"] != "写作类" || d["pricing_model"] != "freemium" || d["hot_rank"] != float64(19) {
		t.Errorf("detail scalar fields = %v", d)
	}
	tags, _ := d["tags"].([]interface{})
	slugs, _ := d["tag_slugs"].([]interface{})
	if len(tags) != 2 || len(slugs) != 2 || tags[0] != "大语言模型" || slugs[0] != "llm" || tags[1] != "对话" || slugs[1] != "chat" {
		t.Errorf("tags/tag_slugs = %v / %v", tags, slugs)
	}
	if got := len(d["related_professions"].([]interface{})); got != 2 {
		t.Errorf("related_professions len = %d, want 2（全量）", got)
	}
	if got := len(d["related_articles"].([]interface{})); got != 1 {
		t.Errorf("related_articles len = %d, want 1", got)
	}
	if got := len(d["related_paths"].([]interface{})); got != 1 {
		t.Errorf("related_paths len = %d, want 1", got)
	}
	if got := len(d["related_chapters"].([]interface{})); got != 1 {
		t.Errorf("related_chapters len = %d, want 1", got)
	}
	if got := len(d["related_tools"].([]interface{})); got != 1 {
		t.Errorf("related_tools len = %d, want 1", got)
	}
	wf := d["related_professions"].([]interface{})[0].(map[string]interface{})
	for _, k := range []string{"id", "name", "slug", "risk_level", "risk_score", "scene_label", "reason"} {
		if _, ok := wf[k]; !ok {
			t.Errorf("related_professions item missing %q: %v", k, wf)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 匿名恰好 5 条 SQL
	}
}

// 登录详情：+1 条 favorites（共 6 条 SQL）；每项带 is_favorited boolean。
func TestToolDetailLoggedInIsFavorited(t *testing.T) {
	h, mock := newUnorderedListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(detailSelectColumns + detailFromSlug)).
		WithArgs("chatgpt").
		WillReturnRows(sqlmock.NewRows(detailRowColumns).AddRow(detailTestRow(1, "chatgpt")...))
	expectHandlerDetailExtras(mock, 1)
	mock.ExpectQuery(regexp.QuoteMeta(hFavSQL)).WithArgs("user-1", "1").
		WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))

	req := httptest.NewRequest(http.MethodGet, "/api/tools/chatgpt", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.CtxUserID, "user-1"))
	rec := httptest.NewRecorder()
	h.ToolDetail(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if raw.Data["is_favorited"] != true {
		t.Errorf("is_favorited = %v, want true", raw.Data["is_favorited"])
	}
	if _, ok := raw.Data["profession_chips"]; ok {
		t.Errorf("detail must not contain profession_chips")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 登录恰好 6 条 SQL
	}
}

// 不存在 / 下线 / 已删 → HTTP 404 JSON {code:404,message:"tool not found"}；不发关联查询。
func TestToolDetailNotFound404JSON(t *testing.T) {
	types.SetupErrorHandler("tool-svc-test")
	t.Cleanup(func() { httpx.SetErrorHandlerCtx(nil) })

	h, mock := newUnorderedListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(detailSelectColumns + detailFromSlug)).
		WithArgs("offline-tool").
		WillReturnRows(sqlmock.NewRows(detailRowColumns))

	req := httptest.NewRequest(http.MethodGet, "/api/tools/offline-tool", nil)
	rec := httptest.NewRecorder()
	h.ToolDetail(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("body not JSON: %v (%s)", err, rec.Body.String())
	}
	if env.Code != 404 || env.Message != "tool not found" {
		t.Errorf("body = %+v, want code=404 message=tool not found", env)
	}
	if strings.Contains(rec.Body.String(), "SQL") || strings.Contains(rec.Body.String(), "SELECT") {
		t.Errorf("404 body leaks SQL: %s", rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 单区块失败降级：related_professions 查询失败 → 该块 []，其余区块正常，HTTP 仍 200。
func TestToolDetailDegradesSingleBlock(t *testing.T) {
	h, mock := newUnorderedListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(detailSelectColumns + detailFromSlug)).
		WithArgs("chatgpt").
		WillReturnRows(sqlmock.NewRows(detailRowColumns).AddRow(detailTestRow(1, "chatgpt")...))
	mock.ExpectQuery(regexp.QuoteMeta(hProfSQL)).WithArgs(uint(1)).WillReturnError(errors.New("query failed"))
	mock.ExpectQuery(regexp.QuoteMeta(hArticleSQL)).WithArgs(uint(1), 5).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "source_name", "published_at"}).
			AddRow(30519, "OpenAI 发布新模型", "机器之心", time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)))
	mock.ExpectQuery(regexp.QuoteMeta(hPathSQL)).WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows([]string{"chapter_id", "id", "note", "sort_order", "path_id", "path_title", "path_slug", "chapter_row_id", "chapter_title", "chapter_order_index"}))
	mock.ExpectQuery(regexp.QuoteMeta(hToolsSQL)).WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "pricing_model", "relation_type", "note"}).
			AddRow(2, "Claude", "claude", "🧠", "desc", "freemium", "alternative", "note"))

	req := httptest.NewRequest(http.MethodGet, "/api/tools/chatgpt", nil)
	rec := httptest.NewRecorder()
	h.ToolDetail(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if string(raw.Data["related_professions"]) != "[]" {
		t.Errorf("related_professions = %s, want []", raw.Data["related_professions"])
	}
	if string(raw.Data["related_paths"]) != "[]" || string(raw.Data["related_chapters"]) != "[]" {
		t.Errorf("paths/chapters = %s / %s, want []", raw.Data["related_paths"], raw.Data["related_chapters"])
	}
	if !strings.Contains(string(raw.Data["related_articles"]), `"id":30519`) {
		t.Errorf("related_articles should survive: %s", raw.Data["related_articles"])
	}
	if !strings.Contains(string(raw.Data["related_tools"]), `"slug":"claude"`) {
		t.Errorf("related_tools should survive: %s", raw.Data["related_tools"])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// id/:id 匿名：字段变体同详情（is_online/tags/tag_slugs），无任何 related_*、无 popularity；
// 不查关联区块（仅主查询 1 条 SQL）。
func TestToolDetailByIDAnonymous(t *testing.T) {
	h, mock := newUnorderedListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(detailSelectColumns + detailFromID)).
		WithArgs(uint(3)).
		WillReturnRows(sqlmock.NewRows(detailRowColumns).AddRow(detailTestRow(3, "notion-ai")...))

	req := httptest.NewRequest(http.MethodGet, "/api/tools/id/3", nil)
	rec := httptest.NewRecorder()
	h.ToolDetailByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if raw.Code != 200 || raw.Data["is_online"] != true || raw.Data["slug"] != "notion-ai" || raw.Data["pricing_model"] != "freemium" {
		t.Errorf("data = %v", raw.Data)
	}
	if tags, ok := raw.Data["tags"].([]interface{}); !ok || len(tags) != 2 || tags[0] != "大语言模型" {
		t.Errorf("tags = %v", raw.Data["tags"])
	}
	if slugs, ok := raw.Data["tag_slugs"].([]interface{}); !ok || len(slugs) != 2 || slugs[1] != "chat" {
		t.Errorf("tag_slugs = %v", raw.Data["tag_slugs"])
	}
	for k := range raw.Data {
		if strings.HasPrefix(k, "related_") {
			t.Errorf("id/:id must not contain %s", k)
		}
	}
	for _, forbidden := range []string{"popularity", "is_favorited", "profession_chips"} {
		if _, ok := raw.Data[forbidden]; ok {
			t.Errorf("id/:id anonymous must not contain %q", forbidden)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// id/:id：不存在 / 下线 / 已删（如 id=20）→ 404 JSON；登录时 favorited=false 也照常 404（不查 favorites）。
func TestToolDetailByIDNotFound404JSON(t *testing.T) {
	types.SetupErrorHandler("tool-svc-test")
	t.Cleanup(func() { httpx.SetErrorHandlerCtx(nil) })

	h, mock := newUnorderedListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(detailSelectColumns + detailFromID)).
		WithArgs(uint(20)).
		WillReturnRows(sqlmock.NewRows(detailRowColumns))

	req := httptest.NewRequest(http.MethodGet, "/api/tools/id/20", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.CtxUserID, "user-1"))
	rec := httptest.NewRecorder()
	h.ToolDetailByID(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("body not JSON: %v (%s)", err, rec.Body.String())
	}
	if env.Code != 404 || env.Message != "tool not found" {
		t.Errorf("body = %+v, want code=404 message=tool not found", env)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// id/:id 登录：+1 条 favorites → is_favorited 键存在（true/false）。
func TestToolDetailByIDLoggedInIsFavorited(t *testing.T) {
	h, mock := newUnorderedListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(detailSelectColumns + detailFromID)).
		WithArgs(uint(3)).
		WillReturnRows(sqlmock.NewRows(detailRowColumns).AddRow(detailTestRow(3, "notion-ai")...))
	mock.ExpectQuery(regexp.QuoteMeta(hFavSQL)).WithArgs("user-1", "3").
		WillReturnRows(sqlmock.NewRows([]string{"1"}))

	req := httptest.NewRequest(http.MethodGet, "/api/tools/id/3", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.CtxUserID, "user-1"))
	rec := httptest.NewRecorder()
	h.ToolDetailByID(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if v, ok := raw.Data["is_favorited"]; !ok || v != false {
		t.Errorf("is_favorited = %v (ok=%v), want false", v, ok)
	}
	for k := range raw.Data {
		if strings.HasPrefix(k, "related_") {
			t.Errorf("id/:id must not contain %s", k)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}
