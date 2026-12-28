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
	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/service"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/zeromicro/go-zero/rest/pathvar"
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
	pathByIDSQL       = "SELECT * FROM learning_paths WHERE id = ? AND status = ? AND is_active = ? ORDER BY learning_paths.id LIMIT 1"
	pathBySlugSQL     = "SELECT * FROM learning_paths WHERE slug = ? AND status = ? AND is_active = ? ORDER BY learning_paths.id LIMIT 1"
	chaptersByPathSQL = "SELECT * FROM path_chapters WHERE path_id = ? AND status = ? ORDER BY order_index ASC"
	chapterByIDSQL    = "SELECT * FROM path_chapters WHERE id = ? AND status = ? ORDER BY path_chapters.id LIMIT 1"
	chapterBySlugSQL  = "SELECT * FROM path_chapters WHERE path_id = ? AND slug = ? AND status = ? ORDER BY path_chapters.id LIMIT 1"
	managementSQL     = "SELECT * FROM learning_path_management WHERE path_id = ? ORDER BY learning_path_management.id LIMIT 1"
	pathToolsSQL      = "SELECT tools.id, tools.name, tools.slug, COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description, path_tool_relation.note, path_tool_relation.sort_order " +
		"FROM path_tool_relation JOIN tools ON tools.id = path_tool_relation.tool_id " +
		"WHERE (path_tool_relation.path_id = ? AND path_tool_relation.chapter_id = ?) AND (tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL) " +
		"ORDER BY path_tool_relation.sort_order ASC, path_tool_relation.tool_id ASC"
	pathToolsBatch3SQL = "SELECT path_tool_relation.chapter_id, tools.id, tools.name, tools.slug, COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description, path_tool_relation.note, path_tool_relation.sort_order " +
		"FROM path_tool_relation JOIN tools ON tools.id = path_tool_relation.tool_id " +
		"WHERE path_tool_relation.path_id = ? AND path_tool_relation.chapter_id IN (?,?,?) AND (tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL) " +
		"ORDER BY path_tool_relation.chapter_id ASC, path_tool_relation.sort_order ASC, path_tool_relation.tool_id ASC"
	pathToolsBatch2SQL = "SELECT path_tool_relation.chapter_id, tools.id, tools.name, tools.slug, COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description, path_tool_relation.note, path_tool_relation.sort_order " +
		"FROM path_tool_relation JOIN tools ON tools.id = path_tool_relation.tool_id " +
		"WHERE path_tool_relation.path_id = ? AND path_tool_relation.chapter_id IN (?,?) AND (tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL) " +
		"ORDER BY path_tool_relation.chapter_id ASC, path_tool_relation.sort_order ASC, path_tool_relation.tool_id ASC"
)

func pathRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "title", "slug", "icon", "description", "difficulty", "level_label",
		"learning_goals", "target_audience", "estimated_days", "estimated_hours",
		"chapter_count", "student_count", "cover_image", "is_featured", "is_active",
		"sort_order", "status", "published_at", "created_at", "updated_at", "access_level",
	}).AddRow(
		1, "零基础入门 AI", "zero-to-ai", "🌱", "路径描述", "beginner", "入门",
		`["目标一"]`, `["人群一"]`, 30, 60,
		2, 100, "", 1, 1,
		1, 1, testTime, testTime, testTime, 0,
	)
}

func chapterRowColumns() []string {
	return []string{
		"id", "path_id", "title", "slug", "description", "content_type", "content",
		"video_url", "external_links", "estimated_hours", "order_index", "is_free",
		"status", "created_at", "updated_at", "access_level",
	}
}

func chapterRows() *sqlmock.Rows {
	return sqlmock.NewRows(chapterRowColumns()).
		AddRow(4, 1, "ChatGPT 实战应用", "chatgpt-practice", "章节描述", "practice", "# 正文",
			"", "[]", 3, 4, 1, 1, testTime, testTime, 0).
		AddRow(5, 1, "AI 图像生成工具入门", "ai-image-basics", "章节描述2", "article", "# 正文2",
			"", "[]", 4, 5, 1, 1, testTime, testTime, 0)
}

func singleChapterRows() *sqlmock.Rows {
	return sqlmock.NewRows(chapterRowColumns()).
		AddRow(4, 1, "ChatGPT 实战应用", "chatgpt-practice", "章节描述", "practice", "# 正文",
			"", "[]", 3, 4, 1, 1, testTime, testTime, 0)
}

func pathToolsBatchRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"chapter_id", "id", "name", "slug", "icon", "description", "note", "sort_order"}).
		AddRow(0, 1, "ChatGPT", "chatgpt", "🤖", "OpenAI 的模型", "入门必备 · 通用大模型", 1).
		AddRow(0, 2, "Claude", "claude", "🧠", "Anthropic 的模型", "入门必备 · 长文本写作", 2).
		AddRow(4, 1, "ChatGPT", "chatgpt", "🤖", "OpenAI 的模型", "ChatGPT 实战应用主用工具", 4)
}

// expectPathGetByID 既有 GetByID 完整查询流（path 行 + 章节 + 管理数据 + view_count 自增）。
func expectPathGetByID(mock sqlmock.Sqlmock, pathID uint) {
	mock.ExpectQuery(pathByIDSQL).
		WithArgs(pathID, 1, 1).
		WillReturnRows(pathRows())
	mock.ExpectQuery(chaptersByPathSQL).
		WithArgs(pathID, 1).
		WillReturnRows(chapterRows())
	mock.ExpectQuery(managementSQL).
		WithArgs(pathID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec("UPDATE learning_paths SET student_count=\\(student_count \\+ 1\\) WHERE id = \\?").
		WithArgs(pathID).
		WillReturnResult(sqlmock.NewResult(0, 1))
}

// expectPathGetBySlug 既有 GetBySlug 完整查询流。
func expectPathGetBySlug(mock sqlmock.Sqlmock, slug string) {
	mock.ExpectQuery(pathBySlugSQL).
		WithArgs(slug, 1, 1).
		WillReturnRows(pathRows())
	mock.ExpectQuery(chaptersByPathSQL).
		WithArgs(uint(1), 1).
		WillReturnRows(chapterRows())
	mock.ExpectQuery(managementSQL).
		WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec("UPDATE learning_paths SET student_count=\\(student_count \\+ 1\\) WHERE id = \\?").
		WithArgs(uint(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
}

func doPathRequest(t *testing.T, h http.HandlerFunc, method, target string, vars map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(""))
	if vars != nil {
		req = pathvar.WithVars(req, vars)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

type pathToolJSON struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	Note        string `json:"note"`
	SortOrder   int    `json:"sort_order"`
}

func decodeData(t *testing.T, rec *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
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
		t.Fatalf("code = %d (body=%s)", env.Code, rec.Body.String())
	}
	return env.Data
}

// TestGetLearningPathByIDTools GET /api/learning-paths/:id：
// 根 tools 只取路径级 chapter_id=0；chapters_view[].tools 取各章；键恒存在可为 []；形状/排序正确。
func TestGetLearningPathByIDTools(t *testing.T) {
	mock := newHttptestMockDB(t)
	handler := NewLearningPathHandler(service.NewLearningPathService(nil))

	expectPathGetByID(mock, 1)
	// 批量查询：chapterIDs = [0(路径级), 4, 5]
	mock.ExpectQuery(pathToolsBatch3SQL).
		WithArgs(uint(1), uint(0), uint(4), uint(5)).
		WillReturnRows(pathToolsBatchRows())

	rec := doPathRequest(t, handler.GetLearningPathByID, http.MethodGet, "/api/learning-paths/1", nil)
	data := decodeData(t, rec)

	// 根 tools：只来自 chapter_id=0（chatgpt、claude），不含章节 4 的工具
	var rootTools []pathToolJSON
	if err := json.Unmarshal(data["tools"], &rootTools); err != nil {
		t.Fatalf("tools 不是数组: %v (%s)", err, data["tools"])
	}
	if len(rootTools) != 2 || rootTools[0].Slug != "chatgpt" || rootTools[1].Slug != "claude" {
		t.Fatalf("根 tools = %+v, want [chatgpt claude]", rootTools)
	}
	if rootTools[0].ID != 1 || rootTools[0].Name != "ChatGPT" || rootTools[0].Icon != "🤖" ||
		rootTools[0].Description != "OpenAI 的模型" || rootTools[0].Note != "入门必备 · 通用大模型" || rootTools[0].SortOrder != 1 {
		t.Errorf("根 tools[0] 字段不符: %+v", rootTools[0])
	}
	// 字段集合固定：id/name/slug/icon/description/note/sort_order
	var rawTools []map[string]interface{}
	if err := json.Unmarshal(data["tools"], &rawTools); err != nil {
		t.Fatalf("decode raw tools: %v", err)
	}
	if len(rawTools[0]) != 7 {
		t.Errorf("tools 项字段数 = %d, want 7: %v", len(rawTools[0]), rawTools[0])
	}

	// chapters_view[].tools
	var chaptersView []struct {
		ID    uint           `json:"id"`
		Title string         `json:"title"`
		Tools []pathToolJSON `json:"tools"`
	}
	if err := json.Unmarshal(data["chapters_view"], &chaptersView); err != nil {
		t.Fatalf("chapters_view 解析失败: %v (%s)", err, data["chapters_view"])
	}
	if len(chaptersView) != 2 {
		t.Fatalf("len(chapters_view) = %d, want 2", len(chaptersView))
	}
	if chaptersView[0].ID != 4 || len(chaptersView[0].Tools) != 1 || chaptersView[0].Tools[0].Slug != "chatgpt" ||
		chaptersView[0].Tools[0].Note != "ChatGPT 实战应用主用工具" || chaptersView[0].Tools[0].SortOrder != 4 {
		t.Errorf("chapters_view[0].tools = %+v", chaptersView[0].Tools)
	}
	// 章节 5 无工具 → tools 恒存在且为 []（不是 null）
	var rawChapters []map[string]json.RawMessage
	if err := json.Unmarshal(data["chapters_view"], &rawChapters); err != nil {
		t.Fatalf("decode raw chapters_view: %v", err)
	}
	if string(rawChapters[1]["tools"]) != `[]` {
		t.Errorf("chapters_view[1].tools = %s, want []", rawChapters[1]["tools"])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestGetLearningPathBySlugTools GET /api/learning-paths/slug/:slug：同样带根 tools + chapters_view[].tools。
func TestGetLearningPathBySlugTools(t *testing.T) {
	mock := newHttptestMockDB(t)
	handler := NewLearningPathHandler(service.NewLearningPathService(nil))

	expectPathGetBySlug(mock, "zero-to-ai")
	mock.ExpectQuery(pathToolsBatch3SQL).
		WithArgs(uint(1), uint(0), uint(4), uint(5)).
		WillReturnRows(pathToolsBatchRows())

	rec := doPathRequest(t, handler.GetLearningPathBySlug, http.MethodGet, "/api/learning-paths/slug/zero-to-ai", nil)
	data := decodeData(t, rec)

	var rootTools []pathToolJSON
	if err := json.Unmarshal(data["tools"], &rootTools); err != nil {
		t.Fatalf("tools 不是数组: %v (%s)", err, data["tools"])
	}
	if len(rootTools) != 2 || rootTools[0].Slug != "chatgpt" {
		t.Errorf("根 tools = %+v", rootTools)
	}
	if !strings.Contains(string(data["chapters_view"]), `"slug":"chatgpt"`) {
		t.Errorf("chapters_view 未带章节 tools: %s", data["chapters_view"])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestGetPathChaptersTools GET /api/learning-paths/:path_id/chapters：每项 .tools 恒存在。
func TestGetPathChaptersTools(t *testing.T) {
	mock := newHttptestMockDB(t)
	handler := NewLearningPathHandler(service.NewLearningPathService(nil))

	// GetPathChaptersView：先取章节，再 GetByID（access level），再批量取 chapter 4/5 的 tools
	mock.ExpectQuery(chaptersByPathSQL).
		WithArgs(uint(1), 1).
		WillReturnRows(chapterRows())
	expectPathGetByID(mock, 1)
	mock.ExpectQuery(pathToolsBatch2SQL).
		WithArgs(uint(1), uint(4), uint(5)).
		WillReturnRows(sqlmock.NewRows([]string{"chapter_id", "id", "name", "slug", "icon", "description", "note", "sort_order"}).
			AddRow(4, 1, "ChatGPT", "chatgpt", "🤖", "OpenAI 的模型", "ChatGPT 实战应用主用工具", 4))

	rec := doPathRequest(t, handler.GetPathChapters, http.MethodGet, "/api/learning-paths/1/chapters", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var env struct {
		Code int                          `json:"code"`
		Data []map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("响应不是 JSON 数组: %v (%s)", err, rec.Body.String())
	}
	if len(env.Data) != 2 {
		t.Fatalf("len(data) = %d, want 2", len(env.Data))
	}
	// 第 1 章带 tools
	var ch4 []pathToolJSON
	if err := json.Unmarshal(env.Data[0]["tools"], &ch4); err != nil {
		t.Fatalf("chapter 4 tools 解析失败: %v (%s)", err, env.Data[0]["tools"])
	}
	if len(ch4) != 1 || ch4[0].Slug != "chatgpt" || ch4[0].Note != "ChatGPT 实战应用主用工具" || ch4[0].SortOrder != 4 {
		t.Errorf("chapter 4 tools = %+v", ch4)
	}
	// 第 2 章无工具 → []
	if string(env.Data[1]["tools"]) != `[]` {
		t.Errorf("chapter 5 tools = %s, want []", env.Data[1]["tools"])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestGetChapterByIDTools GET /api/learning-paths/chapters/:chapter_id：chapter.tools。
func TestGetChapterByIDTools(t *testing.T) {
	mock := newHttptestMockDB(t)
	handler := NewLearningPathHandler(service.NewLearningPathService(nil))

	mock.ExpectQuery(chapterByIDSQL).
		WithArgs(uint(4), 1).
		WillReturnRows(singleChapterRows())
	// GetPrevNextChapter（上一章 / 下一章，都无）
	mock.ExpectQuery("SELECT \\* FROM path_chapters WHERE path_id = \\? AND id < \\? AND status = \\? ORDER BY order_index DESC.*LIMIT 1").
		WillReturnRows(sqlmock.NewRows(chapterRowColumns()))
	mock.ExpectQuery("SELECT \\* FROM path_chapters WHERE path_id = \\? AND id > \\? AND status = \\? ORDER BY order_index ASC.*LIMIT 1").
		WillReturnRows(sqlmock.NewRows(chapterRowColumns()))
	// GetLearningPathByID(chapter.PathID) 取父路径 access level
	expectPathGetByID(mock, 1)
	// 单章节 tools
	mock.ExpectQuery(pathToolsSQL).
		WithArgs(uint(1), uint(4)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "note", "sort_order"}).
			AddRow(1, "ChatGPT", "chatgpt", "🤖", "OpenAI 的模型", "ChatGPT 实战应用主用工具", 4))

	rec := doPathRequest(t, handler.GetChapterByID, http.MethodGet, "/api/learning-paths/chapters/4", nil)
	data := decodeData(t, rec)

	var chapter struct {
		ID    uint           `json:"id"`
		Tools []pathToolJSON `json:"tools"`
	}
	if err := json.Unmarshal(data["chapter"], &chapter); err != nil {
		t.Fatalf("chapter 解析失败: %v (%s)", err, data["chapter"])
	}
	if chapter.ID != 4 || len(chapter.Tools) != 1 || chapter.Tools[0].Slug != "chatgpt" ||
		chapter.Tools[0].Note != "ChatGPT 实战应用主用工具" || chapter.Tools[0].SortOrder != 4 {
		t.Errorf("chapter.tools = %+v", chapter.Tools)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestGetChapterBySlugTools GET /api/learning-paths/:path_slug/chapters/:chapter_slug：chapter.tools。
func TestGetChapterBySlugTools(t *testing.T) {
	mock := newHttptestMockDB(t)
	handler := NewLearningPathHandler(service.NewLearningPathService(nil))

	// GetLearningPathBySlug(pathSlug)
	expectPathGetBySlug(mock, "zero-to-ai")
	// GetChapterBySlug(pathID=1, "chatgpt-practice")
	mock.ExpectQuery(chapterBySlugSQL).
		WithArgs(uint(1), "chatgpt-practice", 1).
		WillReturnRows(singleChapterRows())
	// GetPrevNextChapter
	mock.ExpectQuery("SELECT \\* FROM path_chapters WHERE path_id = \\? AND id < \\? AND status = \\? ORDER BY order_index DESC.*LIMIT 1").
		WillReturnRows(sqlmock.NewRows(chapterRowColumns()))
	mock.ExpectQuery("SELECT \\* FROM path_chapters WHERE path_id = \\? AND id > \\? AND status = \\? ORDER BY order_index ASC.*LIMIT 1").
		WillReturnRows(sqlmock.NewRows(chapterRowColumns()))
	// GetLearningPathByID(pathID)（access level）
	expectPathGetByID(mock, 1)
	// 单章节 tools（无数据 → []）
	mock.ExpectQuery(pathToolsSQL).
		WithArgs(uint(1), uint(4)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "note", "sort_order"}))

	rec := doPathRequest(t, handler.GetChapterBySlug, http.MethodGet,
		"/api/learning-paths/zero-to-ai/chapters/chatgpt-practice",
		map[string]string{"path_slug": "zero-to-ai", "chapter_slug": "chatgpt-practice"})
	data := decodeData(t, rec)

	var chapter struct {
		ID    uint            `json:"id"`
		Tools json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(data["chapter"], &chapter); err != nil {
		t.Fatalf("chapter 解析失败: %v (%s)", err, data["chapter"])
	}
	if chapter.ID != 4 {
		t.Errorf("chapter.id = %d, want 4", chapter.ID)
	}
	if string(chapter.Tools) != `[]` {
		t.Errorf("chapter.tools = %s, want []（恒存在）", chapter.Tools)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestLearningPathListViewUnchanged 路径列表（LearningPathListView）不新增 tools 键（列表接口不动）。
func TestLearningPathListViewUnchanged(t *testing.T) {
	paths := []models.LearningPath{{ID: 1, Title: "p", AccessLevel: 0}}
	b, err := json.Marshal(service.LearningPathListView(paths, 0))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), `"tools"`) {
		t.Errorf("路径列表项不应含 tools: %s", b)
	}
}
