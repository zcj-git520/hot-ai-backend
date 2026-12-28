package main

import (
	"database/sql/driver"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/zeromicro/go-zero/rest"

	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/service"
)

const testBaseConfig = `Name: tool-svc
Host: 127.0.0.1
Port: 8004
Timeout: 30000
Log:
  Mode: console
  Level: info
  Encoding: plain
`

func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tool-svc.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return p
}

// 不配 Auth 段也必须能起，且 secret 默认值与 auth-sec / content-svc 一致（不弱于现状）。
func TestLoadConfigAuthDefaults(t *testing.T) {
	t.Setenv("TOOL_SVC_AUTH_ACCESS_SECRET", "")
	c, err := loadConfig(writeTempConfig(t, testBaseConfig))
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if c.Auth.AccessSecret != "your-secret-key-change-in-production" {
		t.Errorf("AccessSecret = %q, want default", c.Auth.AccessSecret)
	}
	if c.Auth.AccessExpire != 86400 {
		t.Errorf("AccessExpire = %d, want 86400", c.Auth.AccessExpire)
	}
	if c.Port != 8004 {
		t.Errorf("Port = %d, want 8004", c.Port)
	}
}

func TestLoadConfigAuthFromYaml(t *testing.T) {
	t.Setenv("TOOL_SVC_AUTH_ACCESS_SECRET", "")
	cfg := testBaseConfig + `
Auth:
  AccessSecret: from-yaml-secret
  AccessExpire: 86400
`
	c, err := loadConfig(writeTempConfig(t, cfg))
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if c.Auth.AccessSecret != "from-yaml-secret" {
		t.Errorf("AccessSecret = %q, want from-yaml-secret", c.Auth.AccessSecret)
	}
	if c.Auth.AccessExpire != 86400 {
		t.Errorf("AccessExpire = %d, want 86400", c.Auth.AccessExpire)
	}
}

func TestLoadConfigAuthEnvOverridesYaml(t *testing.T) {
	t.Setenv("TOOL_SVC_AUTH_ACCESS_SECRET", "from-env-secret")
	cfg := testBaseConfig + `
Auth:
  AccessSecret: from-yaml-secret
  AccessExpire: 86400
`
	c, err := loadConfig(writeTempConfig(t, cfg))
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if c.Auth.AccessSecret != "from-env-secret" {
		t.Errorf("AccessSecret = %q, want from-env-secret (env should win)", c.Auth.AccessSecret)
	}
}

// 仓库里实际提交的 tool-svc.yaml 必须带 Auth 段，且与 auth-sec 的字段写法一致。
func TestShippedConfigHasAuth(t *testing.T) {
	t.Setenv("TOOL_SVC_AUTH_ACCESS_SECRET", "")
	c, err := loadConfig("etc/tool-svc.yaml")
	if err != nil {
		t.Fatalf("loadConfig etc/tool-svc.yaml: %v", err)
	}
	if c.Auth.AccessSecret == "" || c.Auth.AccessExpire != 86400 {
		t.Errorf("shipped config Auth = %+v, want non-empty secret and AccessExpire=86400", c.Auth)
	}
}

// ---------------------------------------------------------------------------
// T8：同级静态段路由注册 + 回归（验收 9.23：recommend / compare / search / categories
// 不被 /api/tools/:slug 吃掉，且 /api/tools/:slug 详情仍正常）
// ---------------------------------------------------------------------------

// newToolRouteTestServer 用 rest.NewServer + registerRoutes 构造真实 go-zero 路由（含 OptionalAuth，不启动端口）。
func newToolRouteTestServer(t *testing.T, svc *service.ToolService) *rest.Server {
	t.Helper()
	server, err := rest.NewServer(rest.RestConf{Host: "127.0.0.1", Port: 0, Timeout: 3000})
	if err != nil {
		t.Fatalf("rest.NewServer: %v", err)
	}
	registerRoutes(server, "test-jwt-secret", svc)
	return server
}

// TestToolRoutesRegistered 7 条工具路由全部注册成功（无重复/无 panic），静态段与 :slug 并存。
func TestToolRoutesRegistered(t *testing.T) {
	server := newToolRouteTestServer(t, nil)

	got := map[string]int{}
	for _, r := range server.Routes() {
		got[r.Method+" "+r.Path]++
	}
	want := []string{
		"GET /api/tools",
		"GET /api/tools/categories",
		"GET /api/tools/recommend",
		"GET /api/tools/compare",
		"GET /api/tools/search",
		"GET /api/tools/:slug",
		"GET /api/tools/id/:id",
	}
	for _, r := range want {
		if got[r] != 1 {
			t.Errorf("路由 %q 注册次数 = %d, 期望 1", r, got[r])
		}
	}
	if len(got) != len(want) {
		t.Errorf("注册路由数 = %d, 期望 %d: %v", len(got), len(want), got)
	}
}

const (
	rtListSelect = "SELECT tools.id, tools.name, tools.slug, tools.icon, tools.description, " +
		"tools.official_url, tools.documentation_url, tools.pricing, tools.pricing_description, " +
		"tools.category_id, COALESCE(tc.name, '') AS category_name, tools.difficulty, " +
		"tools.rating, tools.review_count, tools.view_count, tools.featured, tools.status, " +
		"tools.external_id, tools.created_by, tools.updated_by, tools.created_at, tools.updated_at, " +
		"tools.deleted_at, tools.is_online, tools.access_level, " +
		"COALESCE(tools.pricing_model, '') AS pricing_model, tools.use_cases, tools.hot_rank, tools.aliases"

	rtDetailSelect = rtListSelect + ", " +
		"(SELECT GROUP_CONCAT(tt.name ORDER BY tr.tag_id ASC SEPARATOR '\\t') FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id) AS tag_names, " +
		"(SELECT GROUP_CONCAT(tt.slug ORDER BY tr.tag_id ASC SEPARATOR '\\t') FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id) AS tag_slugs"

	rtDetailSlugSQL = rtDetailSelect + " FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE " +
		"tools.slug = ? AND tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL LIMIT 1"

	rtCategoriesSQL = "SELECT tc.id, tc.name, tc.slug, tc.icon, tc.description, tc.sort_order, tc.featured, tc.status, tc.created_at, tc.updated_at, tc.deleted_at, COUNT(*) AS tool_count " +
		"FROM tool_categories tc " +
		"JOIN tools t ON t.category_id = tc.id AND t.deleted_at IS NULL AND t.status = 1 AND t.is_online = 1 " +
		"WHERE tc.deleted_at IS NULL AND tc.status = 1 " +
		"GROUP BY tc.id, tc.name, tc.slug, tc.icon, tc.description, tc.sort_order, tc.featured, tc.status, tc.created_at, tc.updated_at, tc.deleted_at " +
		"ORDER BY tc.sort_order"
)

type rtEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// TestToolStaticRoutesNotShadowedBySlug 验收 9.23：静态段路由（recommend/compare/search/categories）
// 走真实 go-zero 路由树命中各自 handler（重复请求排除参数节点随机匹配），且 /api/tools/chatgpt 仍走详情。
func TestToolStaticRoutesNotShadowedBySlug(t *testing.T) {
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	svc := service.NewToolService(repository.NewToolRepository(sqlDB))
	server := newToolRouteTestServer(t, svc)

	doGet := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		return rec
	}

	// 1) /api/tools/compare、/api/tools/search：静态占位 → 404 JSON（不查库；若被 :slug 吃掉会去查库 → 500）
	placeholders := []struct{ path, wantMsg string }{
		{"/api/tools/compare", "compare not available in P0"},
		{"/api/tools/search", "search not available; use GET /api/tools?search="},
	}
	for _, tc := range placeholders {
		for i := 0; i < 20; i++ {
			rec := doGet(tc.path)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s 第 %d 次：status = %d, want 404; body=%s", tc.path, i, rec.Code, rec.Body.String())
			}
			var env rtEnvelope
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("%s 响应不是 JSON: %v (body=%s)", tc.path, err, rec.Body.String())
			}
			if env.Code != 404 || env.Message != tc.wantMsg {
				t.Errorf("%s body = {code:%d,message:%q}, want {404,%q}", tc.path, env.Code, env.Message, tc.wantMsg)
			}
		}
	}

	// 2) /api/tools/recommend：匿名无参 → 200 {profession:null,list:[],total:0}，不查库
	for i := 0; i < 20; i++ {
		rec := doGet("/api/tools/recommend")
		if rec.Code != http.StatusOK {
			t.Fatalf("/api/tools/recommend 第 %d 次：status = %d, want 200; body=%s", i, rec.Code, rec.Body.String())
		}
		var env rtEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("recommend 响应不是 JSON: %v (body=%s)", err, rec.Body.String())
		}
		var data struct {
			Profession json.RawMessage `json:"profession"`
			List       json.RawMessage `json:"list"`
			Total      int             `json:"total"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("recommend data 解析失败: %v (%s)", err, env.Data)
		}
		if env.Code != 200 || string(data.Profession) != "null" || string(data.List) != "[]" || data.Total != 0 {
			t.Errorf("recommend 第 %d 次 body = %s", i, rec.Body.String())
		}
	}

	// 3) /api/tools/categories：静态段正常命中 ToolCategories，返回数组（含 tool_count）
	catNow := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		mock.ExpectQuery(regexp.QuoteMeta(rtCategoriesSQL)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "sort_order", "featured", "status", "created_at", "updated_at", "deleted_at", "tool_count"}).
				AddRow(1, "写作类", "writing", "✍️", "desc", 1, true, 1, catNow, catNow, nil, 6).
				AddRow(2, "图像类", "image", "🎨", "desc", 2, true, 1, catNow, catNow, nil, 4))
		rec := doGet("/api/tools/categories")
		if rec.Code != http.StatusOK {
			t.Fatalf("/api/tools/categories 第 %d 次：status = %d; body=%s", i, rec.Code, rec.Body.String())
		}
		var env rtEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("categories 响应不是 JSON: %v", err)
		}
		var cats []struct {
			Slug      string `json:"slug"`
			ToolCount int64  `json:"tool_count"`
		}
		if err := json.Unmarshal(env.Data, &cats); err != nil || len(cats) != 2 || cats[0].Slug != "writing" || cats[0].ToolCount != 6 {
			t.Errorf("categories 第 %d 次 data = %s (err=%v)", i, env.Data, err)
		}
	}

	// 4) /api/tools/chatgpt 仍走 :slug 详情：主查询命中（4 个关联查询未注册 → 按 T6 设计单块失败降级为 []，仍 200）
	detailCols := append(append([]string{}, rtListColumns...), "tag_names", "tag_slugs")
	now := time.Date(2026, 11, 16, 15, 19, 34, 0, time.UTC)
	detailRow := []driver.Value{
		1, "ChatGPT", "chatgpt", "🤖", "desc", "https://o", "https://d", `{"price":"$10"}`, "定价说明",
		1, "写作类", "beginner", 0.0, 0, 0, true, 1,
		nil, "system", nil, now, now, nil, true, 2,
		"freemium", `["文案写作"]`, 19, `["GPT"]`,
		"大语言模型\t对话", "llm\tchat",
	}
	mock.ExpectQuery(regexp.QuoteMeta(rtDetailSlugSQL)).WithArgs("chatgpt").
		WillReturnRows(sqlmock.NewRows(detailCols).AddRow(detailRow...))
	rec := doGet("/api/tools/chatgpt")
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/tools/chatgpt status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var env rtEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("detail 响应不是 JSON: %v", err)
	}
	var detail map[string]json.RawMessage
	if err := json.Unmarshal(env.Data, &detail); err != nil {
		t.Fatalf("detail data 解析失败: %v (%s)", err, env.Data)
	}
	if string(detail["slug"]) != `"chatgpt"` || string(detail["is_online"]) != "true" || string(detail["tag_slugs"]) != `["llm","chat"]` {
		t.Errorf("detail slug/is_online/tag_slugs = %s / %s / %s", detail["slug"], detail["is_online"], detail["tag_slugs"])
	}
	if string(detail["related_professions"]) != "[]" || string(detail["related_tools"]) != "[]" {
		t.Errorf("detail 降级区块应为 []：related_professions=%s related_tools=%s", detail["related_professions"], detail["related_tools"])
	}
	if _, ok := detail["popularity"]; ok {
		t.Errorf("detail must not contain popularity")
	}
	if strings.Contains(rec.Body.String(), `"is_favorited"`) {
		t.Errorf("anonymous detail must not contain is_favorited")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

var rtListColumns = []string{
	"id", "name", "slug", "icon", "description", "official_url", "documentation_url", "pricing", "pricing_description",
	"category_id", "category_name", "difficulty", "rating", "review_count", "view_count", "featured", "status",
	"external_id", "created_by", "updated_by", "created_at", "updated_at", "deleted_at", "is_online", "access_level",
	"pricing_model", "use_cases", "hot_rank", "aliases",
}
