package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

const (
	profEventsSelectSQL  = "SELECT profession_tool_relation.profession_id, COALESCE(professions.name, '') AS profession_name, COALESCE(profession_tool_relation.scene_label, '') AS scene_label, COALESCE(profession_tool_relation.reason, '') AS reason, profession_tool_relation.sort_order FROM profession_tool_relation LEFT JOIN professions ON professions.id = profession_tool_relation.profession_id"
	articleRelsSelectSQL = "SELECT article_tool_relation.article_id, COALESCE(articles.title, '') AS title, article_tool_relation.source, article_tool_relation.score, article_tool_relation.created_at FROM article_tool_relation LEFT JOIN articles ON articles.id = article_tool_relation.article_id"
	pathRelsSelectSQL    = "SELECT path_tool_relation.path_id, COALESCE(learning_paths.title, '') AS path_title, path_tool_relation.chapter_id, COALESCE(path_chapters.title, '') AS chapter_title, COALESCE(path_tool_relation.note, '') AS note, path_tool_relation.sort_order FROM path_tool_relation LEFT JOIN learning_paths ON learning_paths.id = path_tool_relation.path_id LEFT JOIN path_chapters ON path_chapters.id = path_tool_relation.chapter_id AND path_chapters.path_id = path_tool_relation.path_id"
	toolRelsSelectSQL    = "SELECT tool_relations.related_tool_id, COALESCE(tools.name, '') AS name, COALESCE(tools.slug, '') AS slug, COALESCE(tools.icon, '') AS icon, tool_relations.relation_type, COALESCE(tool_relations.note, '') AS note, tool_relations.sort_order FROM tool_relations LEFT JOIN tools ON tools.id = tool_relations.related_tool_id"
)

// ---------------------------------------------------------------------------
// GET /api/admin/tools/:id/relations
// ---------------------------------------------------------------------------

func TestAdminGetToolRelations(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	expectToolExists(mock, 5)
	mock.ExpectQuery(profEventsSelectSQL + " WHERE profession_tool_relation.tool_id = ? ORDER BY profession_tool_relation.sort_order ASC, profession_tool_relation.id ASC").
		WillReturnRows(sqlmock.NewRows([]string{"profession_id", "profession_name", "scene_label", "reason", "sort_order"}).
			AddRow(1, "设计师", "qa-场景", "qa-设计师场景", 1))
	mock.ExpectQuery(articleRelsSelectSQL + " WHERE article_tool_relation.tool_id = ? ORDER BY article_tool_relation.created_at DESC, article_tool_relation.id DESC").
		WillReturnRows(sqlmock.NewRows([]string{"article_id", "title", "source", "score", "created_at"}).
			AddRow(30519, "测试文章", "manual", 1.0, testTime).
			AddRow(30520, "AI 文章", "ai", 0.85, testTime.Add(-time.Hour)))
	mock.ExpectQuery(pathRelsSelectSQL + " WHERE path_tool_relation.tool_id = ? ORDER BY path_tool_relation.path_id ASC, path_tool_relation.chapter_id ASC, path_tool_relation.sort_order ASC, path_tool_relation.id ASC").
		WillReturnRows(sqlmock.NewRows([]string{"path_id", "path_title", "chapter_id", "chapter_title", "note", "sort_order"}).
			AddRow(1, "零基础入门 AI", 0, "", "路径级", 1).
			AddRow(1, "零基础入门 AI", 4, "ChatGPT 实战应用", "qa-章节推荐", 2))
	mock.ExpectQuery(toolRelsSelectSQL + " WHERE tool_relations.tool_id = ? ORDER BY tool_relations.sort_order ASC, tool_relations.id ASC").
		WillReturnRows(sqlmock.NewRows([]string{"related_tool_id", "name", "slug", "icon", "relation_type", "note", "sort_order"}).
			AddRow(1, "ChatGPT", "chatgpt", "🤖", "related", "qa-相关", 1))

	rec := doAdminRequest(t, h.GetToolRelations, http.MethodGet, "/api/admin/tools/5/relations", "", map[string]string{"id": "5"}, "")
	env := expectAdminOK(t, rec)

	var data struct {
		Professions []map[string]interface{} `json:"professions"`
		Articles    []map[string]interface{} `json:"articles"`
		Paths       []map[string]interface{} `json:"paths"`
		Related     []map[string]interface{} `json:"related_tools"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if len(data.Professions) != 1 || data.Professions[0]["profession_name"] != "设计师" || data.Professions[0]["profession_id"] != float64(1) {
		t.Errorf("professions = %v", data.Professions)
	}
	if len(data.Articles) != 2 || data.Articles[0]["article_id"] != float64(30519) || data.Articles[0]["source"] != "manual" || data.Articles[0]["title"] != "测试文章" {
		t.Errorf("articles = %v", data.Articles)
	}
	if len(data.Paths) != 2 || data.Paths[0]["chapter_title"] != "" || data.Paths[0]["chapter_id"] != float64(0) ||
		data.Paths[1]["chapter_title"] != "ChatGPT 实战应用" || data.Paths[1]["path_title"] != "零基础入门 AI" {
		t.Errorf("paths = %v", data.Paths)
	}
	if len(data.Related) != 1 || data.Related[0]["slug"] != "chatgpt" || data.Related[0]["name"] != "ChatGPT" ||
		data.Related[0]["icon"] != "🤖" || data.Related[0]["relation_type"] != "related" {
		t.Errorf("related_tools = %v", data.Related)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

func TestAdminGetToolRelationsNotFound(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()
	mock.ExpectQuery(toolExistsSQL).WillReturnRows(sqlmock.NewRows([]string{"id"}))

	rec := doAdminRequest(t, h.GetToolRelations, http.MethodGet, "/api/admin/tools/404/relations", "", map[string]string{"id": "404"}, "")
	expectAdminError(t, rec, http.StatusNotFound, 404, "tool not found")
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// ---------------------------------------------------------------------------
// PUT /api/admin/tools/:id/relations 校验失败：400 且不落库（无 BEGIN）
// ---------------------------------------------------------------------------

func TestAdminUpdateToolRelationsValidation(t *testing.T) {
	t.Run("chapter 不属于 path", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		expectToolExists(mock, 5)
		mock.ExpectQuery("SELECT id FROM learning_paths WHERE id IN (?)").
			WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
		mock.ExpectQuery("SELECT id, path_id FROM path_chapters WHERE id IN (?)").
			WillReturnRows(sqlmock.NewRows([]string{"id", "path_id"}).AddRow(5, 2))

		body := `{"paths":[{"path_id":1,"chapter_id":5,"note":"qa-章节推荐","sort_order":1}]}`
		rec := doAdminRequest(t, h.UpdateToolRelations, http.MethodPut, "/api/admin/tools/5/relations", body, map[string]string{"id": "5"}, "")
		expectAdminError(t, rec, http.StatusBadRequest, 400, "invalid relations: chapter does not belong to path")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("校验失败不应落库（无 BEGIN/写语句）: %v", err)
		}
	})

	t.Run("related_tool_id 不能是自身", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		expectToolExists(mock, 5)

		body := `{"related_tools":[{"related_tool_id":5,"relation_type":"related","note":"x","sort_order":1}]}`
		rec := doAdminRequest(t, h.UpdateToolRelations, http.MethodPut, "/api/admin/tools/5/relations", body, map[string]string{"id": "5"}, "")
		expectAdminError(t, rec, http.StatusBadRequest, 400, "invalid relations: related_tool_id cannot be the tool itself")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("relation_type 非法", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		expectToolExists(mock, 5)

		body := `{"related_tools":[{"related_tool_id":1,"relation_type":"sibling","note":"x","sort_order":1}]}`
		rec := doAdminRequest(t, h.UpdateToolRelations, http.MethodPut, "/api/admin/tools/5/relations", body, map[string]string{"id": "5"}, "")
		expectAdminError(t, rec, http.StatusBadRequest, 400, "invalid relations: invalid relation_type value")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("同一数组内重复", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		expectToolExists(mock, 5)

		body := `{"professions":[{"profession_id":1,"scene_label":"a","reason":"b","sort_order":1},{"profession_id":1,"scene_label":"c","reason":"d","sort_order":2}]}`
		rec := doAdminRequest(t, h.UpdateToolRelations, http.MethodPut, "/api/admin/tools/5/relations", body, map[string]string{"id": "5"}, "")
		expectAdminError(t, rec, http.StatusBadRequest, 400, "invalid relations: duplicate profession_id 1")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("外键不存在 → article not found", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		expectToolExists(mock, 5)
		mock.ExpectQuery("SELECT id FROM articles WHERE id IN (?,?)").
			WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))

		body := `{"articles":[{"article_id":1},{"article_id":999}]}`
		rec := doAdminRequest(t, h.UpdateToolRelations, http.MethodPut, "/api/admin/tools/5/relations", body, map[string]string{"id": "5"}, "")
		expectAdminError(t, rec, http.StatusBadRequest, 400, "invalid relations: article not found")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("工具不存在 → 404", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		mock.ExpectQuery(toolExistsSQL).WillReturnRows(sqlmock.NewRows([]string{"id"}))

		rec := doAdminRequest(t, h.UpdateToolRelations, http.MethodPut, "/api/admin/tools/404/relations", `{}`, map[string]string{"id": "404"}, "")
		expectAdminError(t, rec, http.StatusNotFound, 404, "tool not found")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})
}

// TestAdminUpdateToolRelationsSuccess 四类关联整体替换 + tool_relations 双向写入。
func TestAdminUpdateToolRelationsSuccess(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	expectToolExists(mock, 5)
	mock.ExpectQuery("SELECT id FROM professions WHERE id IN (?)").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectQuery("SELECT id FROM articles WHERE id IN (?)").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(30519))
	mock.ExpectQuery("SELECT id FROM learning_paths WHERE id IN (?)").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectQuery("SELECT id, path_id FROM path_chapters WHERE id IN (?)").
		WillReturnRows(sqlmock.NewRows([]string{"id", "path_id"}).AddRow(4, 1))
	mock.ExpectQuery("SELECT id FROM tools WHERE id IN (?) AND deleted_at IS NULL").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))

	mock.ExpectBegin()
	mock.ExpectExec("DELETE FROM profession_tool_relation WHERE tool_id = ?").
		WithArgs(5).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO profession_tool_relation (profession_id,tool_id,scene_label,reason,sort_order) VALUES (?,?,?,?,?)").
		WillReturnResult(sqlmock.NewResult(1, 1))

	mock.ExpectExec("DELETE FROM article_tool_relation WHERE tool_id = ?").
		WithArgs(5).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO article_tool_relation (article_id,tool_id,source,score,created_at) VALUES (?,?,?,?,?)").
		WillReturnResult(sqlmock.NewResult(1, 1))

	mock.ExpectExec("DELETE FROM path_tool_relation WHERE tool_id = ?").
		WithArgs(5).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO path_tool_relation (path_id,chapter_id,tool_id,note,sort_order) VALUES (?,?,?,?,?)").
		WillReturnResult(sqlmock.NewResult(1, 1))

	// 先删本工具两方向旧行，再写请求对 + 反向行（B→A）
	mock.ExpectExec("DELETE FROM tool_relations WHERE tool_id = ? OR related_tool_id = ?").
		WithArgs(5, 5).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO tool_relations (tool_id,related_tool_id,relation_type,note,sort_order) VALUES (?,?,?,?,?),(?,?,?,?,?)").
		WithArgs(5, 1, "related", "qa-相关", 1, 1, 5, "related", "qa-相关", 1).
		WillReturnResult(sqlmock.NewResult(1, 2))
	mock.ExpectCommit()

	body := `{"professions":[{"profession_id":1,"scene_label":"qa-场景","reason":"qa-设计师场景","sort_order":1}],
		"articles":[{"article_id":30519,"source":"manual","score":1}],
		"paths":[{"path_id":1,"chapter_id":4,"note":"qa-章节推荐","sort_order":1}],
		"related_tools":[{"related_tool_id":1,"relation_type":"related","note":"qa-相关","sort_order":1}]}`

	rec := doAdminRequest(t, h.UpdateToolRelations, http.MethodPut, "/api/admin/tools/5/relations", body, map[string]string{"id": "5"}, "")
	env := expectAdminOK(t, rec)
	if !strings.Contains(string(env.Data), `"success":true`) {
		t.Errorf("data = %s, want success:true", env.Data)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestAdminUpdateToolRelationsPartial 只出现 related_tools:[] → 只清空这一类，其余不动。
func TestAdminUpdateToolRelationsPartial(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	expectToolExists(mock, 5)
	mock.ExpectBegin()
	mock.ExpectExec("DELETE FROM tool_relations WHERE tool_id = ? OR related_tool_id = ?").
		WithArgs(5, 5).WillReturnResult(sqlmock.NewResult(0, 3))
	mock.ExpectCommit()

	rec := doAdminRequest(t, h.UpdateToolRelations, http.MethodPut, "/api/admin/tools/5/relations", `{"related_tools":[]}`, map[string]string{"id": "5"}, "")
	expectAdminOK(t, rec)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestAdminUpdateToolRelationsArticleDefaults source 缺省 manual、score 缺省 1。
func TestAdminUpdateToolRelationsArticleDefaults(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolHandler()

	expectToolExists(mock, 5)
	mock.ExpectQuery("SELECT id FROM articles WHERE id IN (?)").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(30519))
	mock.ExpectBegin()
	mock.ExpectExec("DELETE FROM article_tool_relation WHERE tool_id = ?").
		WithArgs(5).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO article_tool_relation (article_id,tool_id,source,score,created_at) VALUES (?,?,?,?,?)").
		WithArgs(uint(30519), uint(5), "manual", 1.0, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	rec := doAdminRequest(t, h.UpdateToolRelations, http.MethodPut, "/api/admin/tools/5/relations",
		`{"articles":[{"article_id":30519}]}`, map[string]string{"id": "5"}, "")
	expectAdminOK(t, rec)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// ---------------------------------------------------------------------------
// POST /api/admin/tools/:id/articles/:article_id/confirm
// ---------------------------------------------------------------------------

func TestAdminConfirmArticleRelation(t *testing.T) {
	const confirmSelectSQL = "SELECT id, source FROM article_tool_relation WHERE tool_id = ? AND article_id = ? LIMIT 1"

	t.Run("ai → manual", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		mock.ExpectQuery(confirmSelectSQL).
			WillReturnRows(sqlmock.NewRows([]string{"id", "source"}).AddRow(9, "ai"))
		mock.ExpectExec("UPDATE article_tool_relation SET source=? WHERE id = ?").
			WithArgs("manual", 9).WillReturnResult(sqlmock.NewResult(0, 1))

		rec := doAdminRequest(t, h.ConfirmArticleRelation, http.MethodPost,
			"/api/admin/tools/5/articles/30519/confirm", "", map[string]string{"id": "5", "article_id": "30519"}, "")
		env := expectAdminOK(t, rec)
		if !strings.Contains(string(env.Data), `"success":true`) {
			t.Errorf("data = %s", env.Data)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("已是 manual 幂等 200（不再 UPDATE）", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		mock.ExpectQuery(confirmSelectSQL).
			WillReturnRows(sqlmock.NewRows([]string{"id", "source"}).AddRow(9, "manual"))

		rec := doAdminRequest(t, h.ConfirmArticleRelation, http.MethodPost,
			"/api/admin/tools/5/articles/30519/confirm", "", map[string]string{"id": "5", "article_id": "30519"}, "")
		expectAdminOK(t, rec)
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("关联行不存在 → 404 relation not found", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolHandler()
		mock.ExpectQuery(confirmSelectSQL).WillReturnRows(sqlmock.NewRows([]string{"id", "source"}))

		rec := doAdminRequest(t, h.ConfirmArticleRelation, http.MethodPost,
			"/api/admin/tools/5/articles/999/confirm", "", map[string]string{"id": "5", "article_id": "999"}, "")
		expectAdminError(t, rec, http.StatusNotFound, 404, "relation not found")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})
}

// TestPathValueUsesPathvarVars 多参数路由必须从 pathvar.Vars 取参（否则 article_id 会变成 confirm）。
func TestPathValueUsesPathvarVars(t *testing.T) {
	req := newRequestWithVars(http.MethodPost, "/api/admin/tools/5/articles/30519/confirm",
		map[string]string{"id": "5", "article_id": "30519"})
	if got := getPathValue(req, "id"); got != "5" {
		t.Errorf("id = %q, want 5", got)
	}
	if got := getPathValue(req, "article_id"); got != "30519" {
		t.Errorf("article_id = %q, want 30519", got)
	}
}

// ---------------------------------------------------------------------------
// 审核事务（tool_review_handler.go）
// ---------------------------------------------------------------------------

func TestApproveToolWritesRecordInTx(t *testing.T) {
	mock := newAdminMockDB(t)
	h := NewAdminToolReviewHandler()

	mock.ExpectBegin()
	mock.ExpectQuery(toolExistsSQL).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectExec("UPDATE tools SET review_status=? WHERE id = ?").
		WithArgs("approved", 7).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO tool_review_records (tool_id,admin_id,action,reason,created_at) VALUES (?,?,?,?,?)").
		WithArgs(uint(7), "system", "approve", "", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	rec := doAdminRequest(t, h.ApproveTool, http.MethodPost, "/api/admin/tools/7/approve", "", map[string]string{"id": "7"}, "")
	env := expectAdminOK(t, rec)
	if !strings.Contains(string(env.Data), `"success":true`) {
		t.Errorf("data = %s", env.Data)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

func TestRejectToolTransaction(t *testing.T) {
	t.Run("成功：UPDATE + INSERT 同事务", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolReviewHandler()

		mock.ExpectBegin()
		mock.ExpectQuery(toolExistsSQL).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
		mock.ExpectExec("UPDATE tools SET review_status=?,revision_reason=? WHERE id = ?").
			WithArgs("rejected", "不完整", 7).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO tool_review_records (tool_id,admin_id,action,reason,created_at) VALUES (?,?,?,?,?)").
			WithArgs(uint(7), "admin-9", "reject", "不完整", sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		rec := doAdminRequest(t, h.RejectTool, http.MethodPost, "/api/admin/tools/7/reject", `{"reason":"不完整"}`, map[string]string{"id": "7"}, "admin-9")
		expectAdminOK(t, rec)
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("写审核记录失败 → 回滚（不部分成功）", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolReviewHandler()

		mock.ExpectBegin()
		mock.ExpectQuery(toolExistsSQL).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
		mock.ExpectExec("UPDATE tools SET review_status=?,revision_reason=? WHERE id = ?").
			WithArgs("rejected", "不完整", 7).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO tool_review_records (tool_id,admin_id,action,reason,created_at) VALUES (?,?,?,?,?)").
			WillReturnError(errors.New("insert failed"))
		mock.ExpectRollback()

		rec := doAdminRequest(t, h.RejectTool, http.MethodPost, "/api/admin/tools/7/reject", `{"reason":"不完整"}`, map[string]string{"id": "7"}, "")
		expectAdminError(t, rec, http.StatusInternalServerError, 500, "internal server error")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足（应回滚）: %v", err)
		}
	})

	t.Run("原因缺失 → 400 且不落库", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolReviewHandler()
		rec := doAdminRequest(t, h.RejectTool, http.MethodPost, "/api/admin/tools/7/reject", `{"reason":"  "}`, map[string]string{"id": "7"}, "")
		expectAdminError(t, rec, http.StatusBadRequest, 400, "reason is required")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("不应有 DB 操作: %v", err)
		}
	})
}

func TestRequestRevisionTransaction(t *testing.T) {
	t.Run("成功", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolReviewHandler()

		mock.ExpectBegin()
		mock.ExpectQuery(toolExistsSQL).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
		mock.ExpectExec("UPDATE tools SET review_status=?,revision_reason=? WHERE id = ?").
			WithArgs("revision_requested", "请补充定价", 7).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO tool_review_records (tool_id,admin_id,action,reason,created_at) VALUES (?,?,?,?,?)").
			WithArgs(uint(7), "system", "request_revision", "请补充定价", sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		rec := doAdminRequest(t, h.RequestRevision, http.MethodPost, "/api/admin/tools/7/request-revision", `{"reason":"请补充定价"}`, map[string]string{"id": "7"}, "")
		expectAdminOK(t, rec)
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})

	t.Run("工具不存在 → 404 且回滚", func(t *testing.T) {
		mock := newAdminMockDB(t)
		h := NewAdminToolReviewHandler()

		mock.ExpectBegin()
		mock.ExpectQuery(toolExistsSQL).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		mock.ExpectRollback()

		rec := doAdminRequest(t, h.RequestRevision, http.MethodPost, "/api/admin/tools/999/request-revision", `{"reason":"x"}`, map[string]string{"id": "999"}, "")
		expectAdminError(t, rec, http.StatusNotFound, 404, "tool not found")
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sqlmock 期望未满足: %v", err)
		}
	})
}
