package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/types"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// normalizeSQL 去反引号 + 折叠空白，让 sqlmock 期望语句不受引号/空白影响。
func normalizeSQL(s string) string {
	s = strings.ReplaceAll(s, "`", "")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return strings.Join(strings.Fields(s), " ")
}

// adminSQLMatcher 归一化后精确比对 SQL。
func adminSQLMatcher() sqlmock.QueryMatcher {
	return sqlmock.QueryMatcherFunc(func(expectedSQL, actualSQL string) error {
		exp := normalizeSQL(expectedSQL)
		act := normalizeSQL(actualSQL)
		if exp != act {
			return fmt.Errorf("SQL 不匹配:\n expected: %s\n   actual: %s", exp, act)
		}
		return nil
	})
}

// newAdminMockDB 用 sqlmock 替换全局 database.DB，并注册统一的 JSON 错误回调（与 main.go 一致）。
func newAdminMockDB(t *testing.T) sqlmock.Sqlmock {
	t.Helper()

	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(adminSQLMatcher()))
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

	oldDB := database.DB
	database.DB = db
	types.SetupErrorHandler("admin-svc-test")
	t.Cleanup(func() {
		database.DB = oldDB
		httpx.SetErrorHandlerCtx(nil)
		_ = sqlDB.Close()
	})
	return mock
}

// newRequestWithVars 构造带 go-zero pathvar 路径参数的请求（多参数路由测试用）。
func newRequestWithVars(method, target string, vars map[string]string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	return pathvar.WithVars(req, vars)
}

func doAdminRequest(t *testing.T, h http.HandlerFunc, method, target, body string, vars map[string]string, adminID string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if adminID != "" {
		req.Header.Set("X-Admin-ID", adminID)
	}
	if vars != nil {
		req = pathvar.WithVars(req, vars)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

type adminEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func decodeAdminEnvelope(t *testing.T, rec *httptest.ResponseRecorder) adminEnvelope {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json (status=%d body=%s)", ct, rec.Code, rec.Body.String())
	}
	var env adminEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("响应不是 JSON: %v (body=%s)", err, rec.Body.String())
	}
	return env
}

// expectError 断言 HTTP 状态码 + {code,message}
func expectAdminError(t *testing.T, rec *httptest.ResponseRecorder, wantStatus, wantCode int, wantMessage string) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("HTTP status = %d, want %d (body=%s)", rec.Code, wantStatus, rec.Body.String())
	}
	env := decodeAdminEnvelope(t, rec)
	if env.Code != wantCode || env.Message != wantMessage {
		t.Fatalf("error body = {code:%d,message:%q}, want {code:%d,message:%q} (raw=%s)",
			env.Code, env.Message, wantCode, wantMessage, rec.Body.String())
	}
}

func expectAdminOK(t *testing.T, rec *httptest.ResponseRecorder) adminEnvelope {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	env := decodeAdminEnvelope(t, rec)
	if env.Code != 200 || env.Message != "success" {
		t.Fatalf("envelope = %+v, want code=200 message=success (body=%s)", env, rec.Body.String())
	}
	return env
}

var testTime = time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local)

// adminToolRowColumns 列表/详情查询的列（顺序与 SELECT 一致，供 sqlmock 造行）
var adminToolRowColumns = []string{
	"id", "name", "slug", "icon", "description", "official_url", "documentation_url",
	"pricing", "pricing_description", "category_id", "category_name", "difficulty",
	"pricing_model", "use_cases", "aliases", "hot_rank", "rating", "review_count",
	"view_count", "featured", "status", "is_online", "external_id", "created_by",
	"updated_by", "created_at", "updated_at", "deleted_at", "review_status",
	"submitted_at", "submitted_by", "revision_reason", "access_level",
}

func newAdminToolRows() *sqlmock.Rows {
	rows := sqlmock.NewRows(adminToolRowColumns)
	rows.AddRow(
		20, "qa-测试工具", "qa-tool-01", "🧪", "qa- 验收测试工具", "https://example.com/qa", "https://example.com/qa/docs",
		`{"free":{"available":true}}`, "qa-免费", 1, "写作类", "beginner",
		"free", `["qa-场景一","qa-场景二"]`, `["qa-测试工具","qa-test-tool"]`, 0, 0, 0,
		0, false, 1, true, nil, "system",
		nil, testTime, testTime, nil, "approved",
		testTime, "system", "", 0,
	)
	return rows
}

func newAdminTagRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"tool_id", "name", "slug"}).
		AddRow(20, "大语言模型", "llm").
		AddRow(20, "写作", "writing")
}

const adminToolSelectSQL = "SELECT tools.id, tools.name, tools.slug, COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description, COALESCE(tools.official_url, '') AS official_url, COALESCE(tools.documentation_url, '') AS documentation_url, tools.pricing AS pricing, COALESCE(tools.pricing_description, '') AS pricing_description, tools.category_id, COALESCE(tool_categories.name, '') AS category_name, COALESCE(tools.difficulty, '') AS difficulty, COALESCE(tools.pricing_model, '') AS pricing_model, tools.use_cases AS use_cases, tools.aliases AS aliases, tools.hot_rank, COALESCE(tools.rating, 0) AS rating, tools.review_count, tools.view_count, tools.featured, tools.status, tools.is_online, tools.external_id, tools.created_by, tools.updated_by, tools.created_at, tools.updated_at, tools.deleted_at, COALESCE(tools.review_status, '') AS review_status, tools.submitted_at, COALESCE(tools.submitted_by, '') AS submitted_by, COALESCE(tools.revision_reason, '') AS revision_reason, tools.access_level"

const adminTagSelectSQL = "SELECT tool_tag_relations.tool_id, tool_tags.name, tool_tags.slug FROM tool_tag_relations JOIN tool_tags ON tool_tags.id = tool_tag_relations.tag_id"

const toolExistsSQL = "SELECT id FROM tools WHERE id = ? AND deleted_at IS NULL LIMIT 1"

func expectToolExists(mock sqlmock.Sqlmock, id uint) {
	mock.ExpectQuery(toolExistsSQL).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))
}

// ---------------------------------------------------------------------------
// 纯函数：请求解析 / 默认值
// ---------------------------------------------------------------------------

func TestParseToolWriteInputCreateDefaults(t *testing.T) {
	fields := map[string]json.RawMessage{
		"name":      json.RawMessage(`"qa-测试工具"`),
		"slug":      json.RawMessage(`"qa-tool-01"`),
		"pricing":   json.RawMessage(`"{\"free\":{\"available\":true}}"`),
		"use_cases": json.RawMessage(`["qa-场景一","qa-场景二"]`),
		"aliases":   json.RawMessage(`["qa-测试工具","qa-test-tool"]`),
		"tags":      json.RawMessage(`["llm","writing"]`),
		"is_online": json.RawMessage(`1`),
		"featured":  json.RawMessage(`false`),
		"hot_rank":  json.RawMessage(`0`),
		"status":    json.RawMessage(`1`),
	}
	in, err := parseToolWriteInput(fields, true)
	if err != nil {
		t.Fatalf("parseToolWriteInput: %v", err)
	}
	row := in.toInsertRow("system")
	if row.ReviewStatus != "approved" {
		t.Errorf("ReviewStatus = %q, want approved", row.ReviewStatus)
	}
	if row.SubmittedBy != "system" || row.CreatedBy != "system" {
		t.Errorf("submitted_by/created_by = %q/%q, want system/system", row.SubmittedBy, row.CreatedBy)
	}
	if row.SubmittedAt.IsZero() {
		t.Errorf("SubmittedAt 未设置")
	}
	if row.AccessLevel != 0 || row.HotRank != 0 || row.Featured || !row.IsOnline || row.Status != 1 {
		t.Errorf("默认值不符: access_level=%d hot_rank=%d featured=%v is_online=%v status=%d",
			row.AccessLevel, row.HotRank, row.Featured, row.IsOnline, row.Status)
	}
	if row.Difficulty != "beginner" {
		t.Errorf("difficulty 默认 = %q, want beginner", row.Difficulty)
	}
	if row.Pricing == nil || *row.Pricing != `{"free":{"available":true}}` {
		t.Errorf("pricing = %v", row.Pricing)
	}
	if row.UseCases == nil || *row.UseCases != `["qa-场景一","qa-场景二"]` {
		t.Errorf("use_cases = %v", row.UseCases)
	}
	if row.Aliases == nil || *row.Aliases != `["qa-测试工具","qa-test-tool"]` {
		t.Errorf("aliases = %v", row.Aliases)
	}
	if !in.TagsSet || len(in.Tags) != 2 {
		t.Errorf("tags 未解析: set=%v tags=%v", in.TagsSet, in.Tags)
	}
}

func TestParseToolWriteInputValidation(t *testing.T) {
	base := func(extra string) map[string]json.RawMessage {
		s := `{"name":"n","slug":"s"`
		if extra != "" {
			s += "," + extra
		}
		s += "}"
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatalf("bad test json: %v", err)
		}
		return m
	}
	cases := []struct {
		name    string
		extra   string
		wantErr string
	}{
		{"pricing 不是合法 JSON 字符串", `"pricing":"not-json"`, "invalid pricing value"},
		{"pricing 不是字符串（对象）", `"pricing":{"free":{"available":true}}`, "invalid pricing value"},
		{"difficulty 枚举非法", `"difficulty":"expert"`, "invalid difficulty value"},
		{"pricing_model 枚举非法", `"pricing_model":"freeware"`, "invalid pricing_model value"},
		{"status 非 0/1", `"status":2`, "invalid status value"},
		{"is_online 非 bool/0/1", `"is_online":"yes"`, "invalid is_online value"},
		{"is_online 数字 2", `"is_online":2`, "invalid is_online value"},
		{"access_level 越界", `"access_level":3`, "invalid access_level value"},
		{"use_cases 非字符串数组", `"use_cases":"写作"`, "invalid use_cases value"},
		{"aliases 元素非字符串", `"aliases":[1,2]`, "invalid aliases value"},
		{"tags 非数组", `"tags":"llm"`, "invalid tags value"},
		{"hot_rank 非整数", `"hot_rank":"top"`, "invalid hot_rank value"},
		{"name 为空", `"name":""`, "invalid name value"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := parseToolWriteInput(base(c.extra), true)
			if err == nil {
				t.Fatalf("期望 400 %q，实际通过", c.wantErr)
			}
			apiErr, ok := err.(*types.APIError)
			if !ok || apiErr.Code != 400 || apiErr.Message != c.wantErr {
				t.Errorf("err = %#v, want 400 %q", err, c.wantErr)
			}
		})
	}

	// is_online 接受 bool 与 0/1 数字
	for _, raw := range []string{`true`, `false`, `1`, `0`} {
		m := base(`"is_online":` + raw)
		if _, err := parseToolWriteInput(m, false); err != nil {
			t.Errorf("is_online=%s 应接受: %v", raw, err)
		}
	}
}

// ---------------------------------------------------------------------------
// GET /api/admin/tools（列表 + 兼容别名 pending）
// ---------------------------------------------------------------------------

func TestAdminListTools(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	where := "tools.deleted_at IS NULL AND (tools.name LIKE ? OR tools.description LIKE ? OR tools.slug LIKE ?) AND tools.review_status = ? AND tools.category_id = ? AND tools.status = ?"
	mock.ExpectQuery("SELECT count(*) FROM tools WHERE " + where).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(adminToolSelectSQL + " FROM tools LEFT JOIN tool_categories ON tool_categories.id = tools.category_id WHERE " + where +
		" ORDER BY tools.submitted_at DESC, tools.id DESC LIMIT 20").
		WillReturnRows(newAdminToolRows())
	mock.ExpectQuery(adminTagSelectSQL + " WHERE tool_tag_relations.tool_id IN (?) ORDER BY tool_tag_relations.tool_id ASC, tool_tags.id ASC").
		WillReturnRows(newAdminTagRows())

	rec := doAdminRequest(t, h.ListTools, http.MethodGet,
		"/api/admin/tools?page=1&page_size=20&search=qa&review_status=approved&category_id=1&status=1", "", nil, "")
	env := expectAdminOK(t, rec)

	var data struct {
		List     []map[string]interface{} `json:"list"`
		Total    int64                    `json:"total"`
		Page     int                      `json:"page"`
		PageSize int                      `json:"page_size"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Total != 1 || data.Page != 1 || data.PageSize != 20 || len(data.List) != 1 {
		t.Fatalf("unexpected page data: total=%d page=%d page_size=%d len=%d", data.Total, data.Page, data.PageSize, len(data.List))
	}
	item := data.List[0]
	if item["slug"] != "qa-tool-01" || item["category_name"] != "写作类" || item["pricing_model"] != "free" {
		t.Errorf("unexpected item: %v", item)
	}
	if _, has := item["popularity"]; has {
		t.Errorf("admin tool 对象不应含 popularity: %s", rec.Body.String())
	}
	if item["is_online"] != true || item["review_status"] != "approved" || item["submitted_by"] != "system" {
		t.Errorf("unexpected flags: is_online=%v review_status=%v submitted_by=%v",
			item["is_online"], item["review_status"], item["submitted_by"])
	}
	if item["pricing"] != `{"free":{"available":true}}` {
		t.Errorf("pricing = %v", item["pricing"])
	}
	tags, _ := json.Marshal(item["tags"])
	slugs, _ := json.Marshal(item["tag_slugs"])
	if string(tags) != `["大语言模型","写作"]` || string(slugs) != `["llm","writing"]` {
		t.Errorf("tags/tag_slugs = %s / %s", tags, slugs)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestAdminListToolsEmptyList 空结果 list 必须是 [] 不是 null；非法 review_status → 400。
func TestAdminListToolsEmptyAndInvalidFilter(t *testing.T) {
	t.Run("空结果 list=[]", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		mock.ExpectQuery("SELECT count(*) FROM tools WHERE tools.deleted_at IS NULL").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectQuery(adminToolSelectSQL + " FROM tools LEFT JOIN tool_categories ON tool_categories.id = tools.category_id WHERE tools.deleted_at IS NULL ORDER BY tools.submitted_at DESC, tools.id DESC LIMIT 20").
			WillReturnRows(sqlmock.NewRows(adminToolRowColumns))

		rec := doAdminRequest(t, h.ListTools, http.MethodGet, "/api/admin/tools", "", nil, "")
		env := expectAdminOK(t, rec)
		if !strings.Contains(string(env.Data), `"list":[]`) {
			t.Errorf("list 应为 [] 而非 null: %s", env.Data)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("非法 review_status → 400", func(t *testing.T) {
		newAdminMockDB(t)
		h := NewAdminToolHandler()
		rec := doAdminRequest(t, h.ListTools, http.MethodGet, "/api/admin/tools?review_status=bogus", "", nil, "")
		expectAdminError(t, rec, http.StatusBadRequest, 400, "invalid review_status value")
	})

	t.Run("非法 status → 400", func(t *testing.T) {
		newAdminMockDB(t)
		h := NewAdminToolHandler()
		rec := doAdminRequest(t, h.ListTools, http.MethodGet, "/api/admin/tools?status=5", "", nil, "")
		expectAdminError(t, rec, http.StatusBadRequest, 400, "invalid status value")
	})
}

// ---------------------------------------------------------------------------
// POST /api/admin/tools
// ---------------------------------------------------------------------------

func TestAdminCreateTool(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	body := `{"name":"qa-测试工具","slug":"qa-tool-01","icon":"🧪","description":"qa- 验收测试工具","category_id":1,
		"difficulty":"beginner","pricing_model":"free","pricing":"{\"free\":{\"available\":true}}",
		"pricing_description":"qa-免费","use_cases":["qa-场景一","qa-场景二"],"tags":["llm","writing"],
		"aliases":["qa-测试工具","qa-test-tool"],"official_url":"https://example.com/qa",
		"documentation_url":"https://example.com/qa/docs","hot_rank":0,"status":1,"is_online":1}`

	mock.ExpectQuery("SELECT id, slug FROM tool_tags WHERE slug IN (?,?)").
		WillReturnRows(sqlmock.NewRows([]string{"id", "slug"}).AddRow(1, "llm").AddRow(3, "writing"))
	mock.ExpectQuery("SELECT count(*) FROM tools WHERE slug = ?").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

	mock.ExpectBegin()
	insertSQL := "INSERT INTO tools (name,slug,icon,description,official_url,documentation_url,pricing,pricing_description,category_id,difficulty,pricing_model,use_cases,aliases,hot_rank,status,featured,is_online,access_level,review_status,submitted_at,submitted_by,created_by) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"
	mock.ExpectExec(insertSQL).WillReturnResult(sqlmock.NewResult(21, 1))
	mock.ExpectExec("INSERT INTO tool_tag_relations (tool_id,tag_id) VALUES (?,?),(?,?)").
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	mock.ExpectQuery(adminToolSelectSQL + " FROM tools LEFT JOIN tool_categories ON tool_categories.id = tools.category_id WHERE tools.id = ? AND tools.deleted_at IS NULL LIMIT 1").
		WillReturnRows(newAdminToolRows())
	mock.ExpectQuery(adminTagSelectSQL + " WHERE tool_tag_relations.tool_id IN (?) ORDER BY tool_tag_relations.tool_id ASC, tool_tags.id ASC").
		WillReturnRows(newAdminTagRows())

	rec := doAdminRequest(t, h.CreateTool, http.MethodPost, "/api/admin/tools", body, nil, "")
	env := expectAdminOK(t, rec)
	var data struct {
		Success bool          `json:"success"`
		ID      uint          `json:"id"`
		Tool    adminToolView `json:"tool"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if !data.Success || data.ID != 21 || data.Tool.Slug != "qa-tool-01" {
		t.Errorf("unexpected create response: %+v", data)
	}
	if len(data.Tool.Tags) != 2 || len(data.Tool.TagSlugs) != 2 {
		t.Errorf("tags/tag_slugs 未按位填充: %+v / %+v", data.Tool.Tags, data.Tool.TagSlugs)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

func TestAdminCreateToolSlugConflict(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	mock.ExpectQuery("SELECT count(*) FROM tools WHERE slug = ?").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	rec := doAdminRequest(t, h.CreateTool, http.MethodPost, "/api/admin/tools", `{"name":"x","slug":"chatgpt"}`, nil, "")
	expectAdminError(t, rec, http.StatusConflict, 409, "slug exists")
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

func TestAdminCreateToolInvalidTags(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	mock.ExpectQuery("SELECT id, slug FROM tool_tags WHERE slug IN (?,?)").
		WillReturnRows(sqlmock.NewRows([]string{"id", "slug"}).AddRow(1, "llm"))

	rec := doAdminRequest(t, h.CreateTool, http.MethodPost, "/api/admin/tools",
		`{"name":"x","slug":"x","tags":["llm","unknown-tag"]}`, nil, "")
	expectAdminError(t, rec, http.StatusBadRequest, 400, "invalid tags value")
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// ---------------------------------------------------------------------------
// PUT /api/admin/tools/:id（部分更新）
// ---------------------------------------------------------------------------

func TestAdminUpdateToolPartial(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	body := `{"name":"qa-测试工具（已编辑）","description":"qa- 验收测试工具（已编辑）",
		"use_cases":["qa-场景一","qa-场景二","qa-场景三"],"pricing_model":"freemium","hot_rank":0,
		"tags":["llm","writing","office"],"aliases":["qa-测试工具","qa-alias-1","qa-alias-2"]}`

	expectToolExists(mock, 20)
	mock.ExpectQuery("SELECT id, slug FROM tool_tags WHERE slug IN (?,?,?)").
		WillReturnRows(sqlmock.NewRows([]string{"id", "slug"}).
			AddRow(1, "llm").AddRow(3, "writing").AddRow(12, "office"))
	mock.ExpectBegin()
	// 只更新请求体出现的键（按 GORM 排序后的列顺序）
	mock.ExpectExec("UPDATE tools SET aliases=?,description=?,hot_rank=?,name=?,pricing_model=?,use_cases=? WHERE id = ? AND deleted_at IS NULL").
		WithArgs(`["qa-测试工具","qa-alias-1","qa-alias-2"]`, "qa- 验收测试工具（已编辑）", 0, "qa-测试工具（已编辑）", "freemium",
			`["qa-场景一","qa-场景二","qa-场景三"]`, 20).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("DELETE FROM tool_tag_relations WHERE tool_id = ?").
		WithArgs(20).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec("INSERT INTO tool_tag_relations (tool_id,tag_id) VALUES (?,?),(?,?),(?,?)").
		WillReturnResult(sqlmock.NewResult(0, 3))
	mock.ExpectCommit()

	rec := doAdminRequest(t, h.UpdateTool, http.MethodPut, "/api/admin/tools/20", body, map[string]string{"id": "20"}, "")
	env := expectAdminOK(t, rec)
	if !strings.Contains(string(env.Data), `"success":true`) {
		t.Errorf("data = %s, want success:true", env.Data)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

func TestAdminUpdateToolNotFound(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	mock.ExpectQuery(toolExistsSQL).WillReturnRows(sqlmock.NewRows([]string{"id"}))

	rec := doAdminRequest(t, h.UpdateTool, http.MethodPut, "/api/admin/tools/999", `{}`, map[string]string{"id": "999"}, "")
	expectAdminError(t, rec, http.StatusNotFound, 404, "tool not found")
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

func TestAdminUpdateToolSlugConflict(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	expectToolExists(mock, 20)
	mock.ExpectQuery("SELECT count(*) FROM tools WHERE slug = ? AND id <> ?").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	rec := doAdminRequest(t, h.UpdateTool, http.MethodPut, "/api/admin/tools/20", `{"slug":"chatgpt"}`, map[string]string{"id": "20"}, "")
	expectAdminError(t, rec, http.StatusConflict, 409, "slug exists")
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// ---------------------------------------------------------------------------
// DELETE /api/admin/tools/:id
// ---------------------------------------------------------------------------

func TestAdminDeleteTool(t *testing.T) {
	t.Run("软删成功", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		mock.ExpectExec("UPDATE tools SET deleted_at=NOW() WHERE id = ? AND deleted_at IS NULL").
			WithArgs(20).
			WillReturnResult(sqlmock.NewResult(0, 1))

		rec := doAdminRequest(t, h.DeleteTool, http.MethodDelete, "/api/admin/tools/20", "", map[string]string{"id": "20"}, "")
		env := expectAdminOK(t, rec)
		if !strings.Contains(string(env.Data), `"success":true`) {
			t.Errorf("data = %s", env.Data)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("不存在/已删 → 404", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		mock.ExpectExec("UPDATE tools SET deleted_at=NOW() WHERE id = ? AND deleted_at IS NULL").
			WithArgs(404).
			WillReturnResult(sqlmock.NewResult(0, 0))

		rec := doAdminRequest(t, h.DeleteTool, http.MethodDelete, "/api/admin/tools/404", "", map[string]string{"id": "404"}, "")
		expectAdminError(t, rec, http.StatusNotFound, 404, "tool not found")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})
}

// ---------------------------------------------------------------------------
// GET /api/admin/tools/:id
// ---------------------------------------------------------------------------

func TestAdminGetTool(t *testing.T) {
	t.Run("200 {tool, reviews}", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()

		mock.ExpectQuery(adminToolSelectSQL + " FROM tools LEFT JOIN tool_categories ON tool_categories.id = tools.category_id WHERE tools.id = ? AND tools.deleted_at IS NULL LIMIT 1").
			WillReturnRows(newAdminToolRows())
		mock.ExpectQuery(adminTagSelectSQL + " WHERE tool_tag_relations.tool_id IN (?) ORDER BY tool_tag_relations.tool_id ASC, tool_tags.id ASC").
			WillReturnRows(newAdminTagRows())
		mock.ExpectQuery("SELECT * FROM tool_review_records WHERE tool_id = ? ORDER BY created_at DESC").
			WillReturnRows(sqlmock.NewRows([]string{"id", "tool_id", "admin_id", "action", "reason", "created_at"}).
				AddRow(2, 20, "admin-9", "reject", "不完整", testTime).
				AddRow(1, 20, "system", "approve", "", testTime.Add(-time.Hour)))

		rec := doAdminRequest(t, h.GetTool, http.MethodGet, "/api/admin/tools/20", "", map[string]string{"id": "20"}, "")
		env := expectAdminOK(t, rec)
		var data struct {
			Tool    adminToolView `json:"tool"`
			Reviews []struct {
				ID      uint   `json:"id"`
				ToolID  uint   `json:"tool_id"`
				AdminID string `json:"admin_id"`
				Action  string `json:"action"`
				Reason  string `json:"reason"`
			} `json:"reviews"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode data: %v", err)
		}
		if data.Tool.ID != 20 || len(data.Tool.Tags) != 2 || len(data.Tool.TagSlugs) != 2 {
			t.Errorf("unexpected tool: id=%d tags=%v slugs=%v", data.Tool.ID, data.Tool.Tags, data.Tool.TagSlugs)
		}
		if len(data.Reviews) != 2 || data.Reviews[0].Action != "reject" || data.Reviews[1].Action != "approve" {
			t.Errorf("unexpected reviews: %+v", data.Reviews)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("不存在/已软删 → 404", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		mock.ExpectQuery(adminToolSelectSQL + " FROM tools LEFT JOIN tool_categories ON tool_categories.id = tools.category_id WHERE tools.id = ? AND tools.deleted_at IS NULL LIMIT 1").
			WillReturnRows(sqlmock.NewRows(adminToolRowColumns))

		rec := doAdminRequest(t, h.GetTool, http.MethodGet, "/api/admin/tools/404", "", map[string]string{"id": "404"}, "")
		expectAdminError(t, rec, http.StatusNotFound, 404, "tool not found")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})
}
