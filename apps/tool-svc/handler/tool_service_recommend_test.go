package handler

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"hot-ai-backend/internal/middleware"
)

// ---------------------------------------------------------------------------
// T8：GET /api/tools/recommend + /api/tools/compare、/api/tools/search 占位路由
// ---------------------------------------------------------------------------

const (
	recProfByIDSQL   = "SELECT id, name, slug, risk_level, risk_score FROM professions WHERE status = 1 AND (id = ? OR slug = ? OR name = ?) LIMIT 1"
	recProfByNameSQL = "SELECT id, name, slug, risk_level, risk_score FROM professions WHERE status = 1 AND (slug = ? OR name = ?) LIMIT 1"
	recUserPrefsSQL  = "SELECT preferences FROM users WHERE id = ? LIMIT 1"
	recListSQL       = listSelectColumns + ", ptr.scene_label, ptr.reason, ptr.sort_order " +
		"FROM profession_tool_relation ptr " +
		"JOIN tools ON tools.id = ptr.tool_id AND tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL " +
		"LEFT JOIN tool_categories tc ON tc.id = tools.category_id " +
		"WHERE ptr.profession_id = ? " +
		"ORDER BY ptr.sort_order ASC, tools.id ASC"
	recTagsSQL = "SELECT tr.tool_id, tt.name, tt.slug FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id IN (?,?) ORDER BY tr.tool_id ASC, tr.tag_id ASC"
	recFavSQL  = "SELECT target_id FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id IN (?,?)"
)

var (
	recProfColumns = []string{"id", "name", "slug", "risk_level", "risk_score"}
	recListColumns = append(append([]string{}, listRowColumns...), "scene_label", "reason", "sort_order")
)

func recProfRows() *sqlmock.Rows {
	return sqlmock.NewRows(recProfColumns).AddRow(1, "设计师", "designer", "high", 75)
}

func recToolRow(id int, slug, scene, reason string, sortOrder int) []driver.Value {
	return append(listTestToolRow(id, slug), scene, reason, sortOrder)
}

func recTwoRows() *sqlmock.Rows {
	return sqlmock.NewRows(recListColumns).
		AddRow(recToolRow(7, "midjourney", "设计出图", "设计师转型必备", 1)...).
		AddRow(recToolRow(12, "chatgpt", "文案写作", "通用大模型", 2)...)
}

func recTagsRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"tool_id", "name", "slug"}).
		AddRow(7, "图像生成", "image-gen").
		AddRow(12, "大语言模型", "llm").
		AddRow(12, "对话", "chat")
}

// decodeRecommendEnvelope 解析 recommend 响应（data 保留原始 JSON 以断言 null / []）。
type recommendEnvelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Profession json.RawMessage `json:"profession"`
		List       json.RawMessage `json:"list"`
		Total      int             `json:"total"`
	} `json:"data"`
}

func callRecommend(t *testing.T, h *ToolServiceHandler, query string, userID string) (*httptest.ResponseRecorder, recommendEnvelope) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/tools/recommend?"+query, nil)
	if userID != "" {
		req = req.WithContext(context.WithValue(req.Context(), middleware.CtxUserID, userID))
	}
	rec := httptest.NewRecorder()
	h.ToolRecommend(rec, req)
	var env recommendEnvelope
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v (%s)", err, rec.Body.String())
		}
	}
	return rec, env
}

func assertEmptyRecommend(t *testing.T, rec *httptest.ResponseRecorder, env recommendEnvelope) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if env.Code != 200 || env.Message != "success" {
		t.Errorf("envelope = %+v", env)
	}
	if string(env.Data.Profession) != "null" {
		t.Errorf("profession = %s, want null", env.Data.Profession)
	}
	if string(env.Data.List) != "[]" {
		t.Errorf("list = %s, want []", env.Data.List)
	}
	if env.Data.Total != 0 {
		t.Errorf("total = %d, want 0", env.Data.Total)
	}
}

// 按 id / slug / 中文名 命中：profession 查询 1 + 列表 1 + 批量 tags 1 = 3 条（匿名，无 favorites）。
func TestToolRecommendHitByIDSlugName(t *testing.T) {
	cases := []struct {
		name       string
		query      string
		lookupSQL  string
		lookupArgs []driver.Value
	}{
		{"by id", "profession=1", recProfByIDSQL, []driver.Value{uint64(1), "1", "1"}},
		{"by slug", "profession=designer", recProfByNameSQL, []driver.Value{"designer", "designer"}},
		{"by chinese name", "profession=" + url.QueryEscape("设计师"), recProfByNameSQL, []driver.Value{"设计师", "设计师"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, mock := newListTestHandler(t)
			mock.ExpectQuery(regexp.QuoteMeta(tc.lookupSQL)).WithArgs(tc.lookupArgs...).WillReturnRows(recProfRows())
			mock.ExpectQuery(regexp.QuoteMeta(recListSQL)).WithArgs(uint(1)).WillReturnRows(recTwoRows())
			mock.ExpectQuery(regexp.QuoteMeta(recTagsSQL)).WithArgs(uint(7), uint(12)).WillReturnRows(recTagsRows())

			rec, env := callRecommend(t, h, tc.query, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
			}
			if env.Code != 200 || env.Message != "success" {
				t.Errorf("envelope code=%d message=%q", env.Code, env.Message)
			}

			// data.profession 对象
			var prof map[string]interface{}
			if err := json.Unmarshal(env.Data.Profession, &prof); err != nil {
				t.Fatalf("profession not object: %v (%s)", err, env.Data.Profession)
			}
			if prof["id"] != float64(1) || prof["name"] != "设计师" || prof["slug"] != "designer" ||
				prof["risk_level"] != "high" || prof["risk_score"] != float64(75) || len(prof) != 5 {
				t.Errorf("profession = %v", prof)
			}
			if env.Data.Total != 2 {
				t.Errorf("total = %d, want 2", env.Data.Total)
			}

			var list []map[string]interface{}
			if err := json.Unmarshal(env.Data.List, &list); err != nil || len(list) != 2 {
				t.Fatalf("list = %s (err=%v)", env.Data.List, err)
			}
			item := list[0]
			for _, key := range []string{
				"id", "name", "slug", "icon", "description", "category_id", "category_name", "difficulty",
				"pricing_model", "use_cases", "tags", "tag_slugs", "rating", "review_count", "view_count",
				"hot_rank", "aliases", "featured", "is_online", "scene_label", "reason", "sort_order",
			} {
				if _, ok := item[key]; !ok {
					t.Errorf("list[0] missing %q: %v", key, item)
				}
			}
			for _, forbidden := range []string{"is_favorited", "profession_chips", "popularity"} {
				if _, ok := item[forbidden]; ok {
					t.Errorf("anonymous recommend item must not contain %q: %v", forbidden, item)
				}
			}
			if item["id"] != float64(7) || item["slug"] != "midjourney" || item["category_name"] != "写作类" ||
				item["pricing_model"] != "freemium" || item["scene_label"] != "设计出图" ||
				item["reason"] != "设计师转型必备" || item["sort_order"] != float64(1) {
				t.Errorf("list[0] fields = %v", item)
			}
			if item["rating"] != float64(0) || item["review_count"] != float64(0) || item["view_count"] != float64(0) ||
				item["hot_rank"] != float64(19) || item["featured"] != true || item["is_online"] != true {
				t.Errorf("list[0] metrics = %v", item)
			}
			tags, _ := item["tags"].([]interface{})
			slugs, _ := item["tag_slugs"].([]interface{})
			if len(tags) != 1 || tags[0] != "图像生成" || len(slugs) != 1 || slugs[0] != "image-gen" {
				t.Errorf("list[0] tags/tag_slugs = %v / %v", tags, slugs)
			}
			tags1, _ := list[1]["tags"].([]interface{})
			slugs1, _ := list[1]["tag_slugs"].([]interface{})
			if len(tags1) != 2 || tags1[0] != "大语言模型" || tags1[1] != "对话" ||
				len(slugs1) != 2 || slugs1[0] != "llm" || slugs1[1] != "chat" {
				t.Errorf("list[1] tags/tag_slugs = %v / %v", tags1, slugs1)
			}
			if list[1]["scene_label"] != "文案写作" || list[1]["sort_order"] != float64(2) {
				t.Errorf("list[1] = %v", list[1])
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err) // 匿名恰好 3 条 SQL
			}
		})
	}
}

// 匿名无参：不查库 → 200 {profession:null,list:[],total:0}。
func TestToolRecommendAnonymousNoParam(t *testing.T) {
	h, mock := newListTestHandler(t)
	rec, env := callRecommend(t, h, "", "")
	assertEmptyRecommend(t, rec, env)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 不应发出任何 SQL
	}
}

// 未知 profession 值（slug/中文名未匹配 或 数字 id 不存在）→ 200 空集（不 400/404），只发 1 条职业查询。
func TestToolRecommendUnknownProfession(t *testing.T) {
	cases := []struct {
		name       string
		query      string
		lookupSQL  string
		lookupArgs []driver.Value
	}{
		{"unknown slug/name", "profession=" + url.QueryEscape("不存在的职业"), recProfByNameSQL, []driver.Value{"不存在的职业", "不存在的职业"}},
		{"unknown numeric id", "profession=999", recProfByIDSQL, []driver.Value{uint64(999), "999", "999"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, mock := newListTestHandler(t)
			mock.ExpectQuery(regexp.QuoteMeta(tc.lookupSQL)).WithArgs(tc.lookupArgs...).
				WillReturnRows(sqlmock.NewRows(recProfColumns))

			rec, env := callRecommend(t, h, tc.query, "")
			assertEmptyRecommend(t, rec, env)
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err) // 未命中时不再查列表/tags/favorites
			}
		})
	}
}

// 登录且未传 profession：读 users.preferences.primary_profession（中文名）→ 命中；
// SQL 共 5 条：prefs + 职业 + 列表 + 批量 tags + favorites；每项带 is_favorited（true/false）。
func TestToolRecommendLoggedInUsesPrimaryProfession(t *testing.T) {
	h, mock := newListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(recUserPrefsSQL)).WithArgs("user-1").
		WillReturnRows(sqlmock.NewRows([]string{"preferences"}).AddRow(`{"primary_profession":"设计师","theme":"dark"}`))
	mock.ExpectQuery(regexp.QuoteMeta(recProfByNameSQL)).WithArgs("设计师", "设计师").WillReturnRows(recProfRows())
	mock.ExpectQuery(regexp.QuoteMeta(recListSQL)).WithArgs(uint(1)).WillReturnRows(recTwoRows())
	mock.ExpectQuery(regexp.QuoteMeta(recTagsSQL)).WithArgs(uint(7), uint(12)).WillReturnRows(recTagsRows())
	mock.ExpectQuery(regexp.QuoteMeta(recFavSQL)).WithArgs("user-1", "7", "12").
		WillReturnRows(sqlmock.NewRows([]string{"target_id"}).AddRow("7"))

	rec, env := callRecommend(t, h, "", "user-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var prof map[string]interface{}
	if err := json.Unmarshal(env.Data.Profession, &prof); err != nil || prof["name"] != "设计师" {
		t.Errorf("profession = %s (err=%v)", env.Data.Profession, err)
	}
	var list []map[string]interface{}
	if err := json.Unmarshal(env.Data.List, &list); err != nil || len(list) != 2 {
		t.Fatalf("list = %s (err=%v)", env.Data.List, err)
	}
	if env.Data.Total != 2 {
		t.Errorf("total = %d, want 2", env.Data.Total)
	}
	if list[0]["is_favorited"] != true {
		t.Errorf("list[0].is_favorited = %v, want true", list[0]["is_favorited"])
	}
	if list[1]["is_favorited"] != false {
		t.Errorf("list[1].is_favorited = %v, want false", list[1]["is_favorited"])
	}
	if _, ok := list[0]["profession_chips"]; ok {
		t.Errorf("recommend item must not contain profession_chips")
	}
	if strings.Contains(rec.Body.String(), `"popularity"`) {
		t.Errorf("recommend response must not contain popularity")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 登录恰好 5 条 SQL
	}
}

// 登录且无 profession 参数：主职业未填 → 200 空集，只发 1 条 preferences 查询。
func TestToolRecommendLoggedInNoPrimaryProfession(t *testing.T) {
	h, mock := newListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(recUserPrefsSQL)).WithArgs("user-1").
		WillReturnRows(sqlmock.NewRows([]string{"preferences"}).AddRow(`{"theme":"dark"}`))

	rec, env := callRecommend(t, h, "", "user-1")
	assertEmptyRecommend(t, rec, env)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 登录且主职业是自由文本且不在职业表中 → 200 空集（preferences + 职业查询共 2 条，不查列表）。
func TestToolRecommendLoggedInPrimaryProfessionUnknown(t *testing.T) {
	h, mock := newListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(recUserPrefsSQL)).WithArgs("user-1").
		WillReturnRows(sqlmock.NewRows([]string{"preferences"}).AddRow(`{"primary_profession":"宇航员"}`))
	mock.ExpectQuery(regexp.QuoteMeta(recProfByNameSQL)).WithArgs("宇航员", "宇航员").
		WillReturnRows(sqlmock.NewRows(recProfColumns))

	rec, env := callRecommend(t, h, "", "user-1")
	assertEmptyRecommend(t, rec, env)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 登录且读 preferences 失败 → 降级为空集 200（不 500）；不继续查职业/列表。
func TestToolRecommendLoggedInPrefsErrorDegrades(t *testing.T) {
	h, mock := newListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(recUserPrefsSQL)).WithArgs("user-1").
		WillReturnError(errors.New("db down"))

	rec, env := callRecommend(t, h, "", "user-1")
	assertEmptyRecommend(t, rec, env)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 职业命中但在线工具为空：200 {profession:{...}, list:[], total:0}；不再查 tags / favorites（登录也不查）。
func TestToolRecommendMatchedProfessionEmptyList(t *testing.T) {
	h, mock := newListTestHandler(t)
	mock.ExpectQuery(regexp.QuoteMeta(recProfByIDSQL)).WithArgs(uint64(1), "1", "1").WillReturnRows(recProfRows())
	mock.ExpectQuery(regexp.QuoteMeta(recListSQL)).WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows(recListColumns))

	rec, env := callRecommend(t, h, "profession=1", "user-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var prof map[string]interface{}
	if err := json.Unmarshal(env.Data.Profession, &prof); err != nil || prof["id"] != float64(1) {
		t.Errorf("profession = %s (err=%v)", env.Data.Profession, err)
	}
	if string(env.Data.List) != "[]" || env.Data.Total != 0 {
		t.Errorf("list=%s total=%d, want [] / 0", env.Data.List, env.Data.Total)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 仅 2 条：职业 + 列表
	}
}

// 占位路由：compare / search → HTTP 404 JSON（不依赖全局 error handler）。
func TestToolPlaceholderRoutes(t *testing.T) {
	h := NewToolServiceHandler(nil)
	cases := []struct {
		name   string
		handle func(http.ResponseWriter, *http.Request)
		path   string
		want   string
	}{
		{"compare", h.ToolComparePlaceholder, "/api/tools/compare", "compare not available in P0"},
		{"search", h.ToolSearchPlaceholder, "/api/tools/search", "search not available; use GET /api/tools?search="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			tc.handle(rec, req)

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404; body=%s", rec.Code, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
			var env map[string]interface{}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("body not JSON: %v (%s)", err, rec.Body.String())
			}
			if env["code"] != float64(404) || env["message"] != tc.want {
				t.Errorf("body = %v, want {code:404,message:%q}", env, tc.want)
			}
			if _, ok := env["data"]; ok {
				t.Errorf("404 body should not contain data key: %s", rec.Body.String())
			}
			if len(env) != 2 {
				t.Errorf("404 body keys = %v, want only code/message", env)
			}
		})
	}
}
