package service

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/types"
)

// T6 详情主查询 SELECT 列（= 列表 29 列 + 主查询内联的 tags/tag_slugs 两个 GROUP_CONCAT 子查询）。
const svcDetailSelect = svcListSelect + ", " +
	"(SELECT GROUP_CONCAT(tt.name ORDER BY tr.tag_id ASC SEPARATOR '\\t') FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id) AS tag_names, " +
	"(SELECT GROUP_CONCAT(tt.slug ORDER BY tr.tag_id ASC SEPARATOR '\\t') FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id) AS tag_slugs"

const svcDetailSlugFrom = " FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE " +
	"tools.slug = ? AND tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL LIMIT 1"

const svcDetailIDFrom = " FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE " +
	"tools.id = ? AND tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL LIMIT 1"

var svcDetailColumns = append(append([]string{}, svcListColumns...), "tag_names", "tag_slugs")

const (
	svcProfSQL = "SELECT p.id, p.name, p.slug, p.risk_level, p.risk_score, ptr.scene_label, ptr.reason " +
		"FROM profession_tool_relation ptr JOIN professions p ON p.id = ptr.profession_id " +
		"WHERE ptr.tool_id = ? AND p.status = 1 ORDER BY ptr.sort_order ASC, ptr.id ASC"
	svcArticleSQL = "SELECT a.id, a.title, COALESCE(s.name, '') AS source_name, a.published_at " +
		"FROM article_tool_relation r JOIN articles a ON a.id = r.article_id AND a.status = 1 " +
		"LEFT JOIN sources s ON s.id = a.source_id WHERE r.tool_id = ? " +
		"ORDER BY a.published_at DESC, a.id DESC LIMIT ?"
	svcPathSQL = "SELECT pt.chapter_id, pt.id, pt.note, pt.sort_order, " +
		"lp.id AS path_id, lp.title AS path_title, lp.slug AS path_slug, " +
		"pc.id AS chapter_row_id, pc.title AS chapter_title, pc.order_index AS chapter_order_index " +
		"FROM path_tool_relation pt JOIN learning_paths lp ON lp.id = pt.path_id AND lp.status = 1 " +
		"LEFT JOIN path_chapters pc ON pc.id = pt.chapter_id AND pc.status = 1 " +
		"WHERE pt.tool_id = ? ORDER BY pt.sort_order ASC, pt.path_id ASC, pt.chapter_id ASC, pt.id ASC"
	svcToolsSQL = "SELECT rt.id, rt.name, rt.slug, COALESCE(rt.icon, '') AS icon, COALESCE(rt.description, '') AS description, " +
		"COALESCE(rt.pricing_model, '') AS pricing_model, r.relation_type, r.note " +
		"FROM tool_relations r JOIN tools rt ON rt.id = r.related_tool_id AND rt.status = 1 AND rt.is_online = 1 AND rt.deleted_at IS NULL " +
		"WHERE r.tool_id = ? ORDER BY r.sort_order ASC, rt.id ASC"
	svcFavSQL = "SELECT 1 FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id = ? LIMIT 1"
)

func svcDetailRow(id int, slug string) []driver.Value {
	row := svcToolRow(id, slug)
	return append(row, "大语言模型\t对话", "llm\tchat")
}

// newUnorderedToolServiceMock 详情测试用：sqlmock 允许并发查询不按注册顺序匹配。
func newUnorderedToolServiceMock(t *testing.T) (*ToolService, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return NewToolService(repository.NewToolRepository(sqlDB)), mock
}

func expectDetailMain(mock sqlmock.Sqlmock, slug string, row *sqlmock.Rows) {
	mock.ExpectQuery(regexp.QuoteMeta(svcDetailSelect + svcDetailSlugFrom)).WithArgs(slug).WillReturnRows(row)
}

func expectDetailExtras(mock sqlmock.Sqlmock, toolID uint) {
	mock.ExpectQuery(regexp.QuoteMeta(svcProfSQL)).WithArgs(toolID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "risk_level", "risk_score", "scene_label", "reason"}).
			AddRow(1, "设计师", "designer", "high", 75, "设计出图", "r1").
			AddRow(2, "程序员", "programmer", "medium", 55, "日常编码", "r2"))
	mock.ExpectQuery(regexp.QuoteMeta(svcArticleSQL)).WithArgs(toolID, 5).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "source_name", "published_at"}).
			AddRow(30519, "OpenAI 发布新模型", "机器之心", time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)))
	mock.ExpectQuery(regexp.QuoteMeta(svcPathSQL)).WithArgs(toolID).
		WillReturnRows(sqlmock.NewRows([]string{"chapter_id", "id", "note", "sort_order", "path_id", "path_title", "path_slug", "chapter_row_id", "chapter_title", "chapter_order_index"}).
			AddRow(0, 10, "入门必备", 1, 1, "零基础入门 AI", "ai-basics", nil, nil, nil).
			AddRow(4, 11, "主用工具", 2, 1, "零基础入门 AI", "ai-basics", 4, "第 1 章", 1))
	mock.ExpectQuery(regexp.QuoteMeta(svcToolsSQL)).WithArgs(toolID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "pricing_model", "relation_type", "note"}).
			AddRow(2, "Claude", "claude", "🧠", "Anthropic 的模型", "freemium", "alternative", "同类对话模型"))
}

func detailTwoRows() *sqlmock.Rows {
	return sqlmock.NewRows(svcDetailColumns).AddRow(svcDetailRow(1, "chatgpt")...)
}

// 匿名详情：主查询 1 条（含 tags）+ 4 个关联区块 = 5 条 SQL；
// JSON 含相关字段与 related_*（数组），不含 popularity / is_favorited / profession_chips。
func TestToolDetailAnonymous(t *testing.T) {
	svc, mock := newUnorderedToolServiceMock(t)
	expectDetailMain(mock, "chatgpt", detailTwoRows())
	expectDetailExtras(mock, 1)

	res, err := svc.ToolDetail(context.Background(), "chatgpt", "")
	if err != nil {
		t.Fatalf("ToolDetail: %v", err)
	}
	if res.Tool == nil || res.Tool.ID != 1 || !res.Tool.IsOnline {
		t.Fatalf("unexpected tool: %+v", res.Tool)
	}
	if len(res.Tool.Tags) != 2 || res.Tool.Tags[0] != "大语言模型" || res.Tool.TagSlugs[0] != "llm" || res.Tool.TagSlugs[1] != "chat" {
		t.Errorf("tags/tag_slugs = %v / %v", res.Tool.Tags, res.Tool.TagSlugs)
	}
	if res.Extras.IsFavorited != nil {
		t.Errorf("anonymous IsFavorited should be nil")
	}

	raw, err := json.Marshal(ToToolDetailView(res, 0))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(raw)
	for _, want := range []string{
		`"category_name":"写作类"`, `"pricing_model":"freemium"`, `"use_cases":["文案写作"]`,
		`"hot_rank":19`, `"aliases":["GPT"]`, `"is_online":true`,
		`"tags":["大语言模型","对话"]`, `"tag_slugs":["llm","chat"]`,
		`"related_professions":[{"id":1,"name":"设计师"`,
		`"related_articles":[{"id":30519,"title":"OpenAI 发布新模型","source_name":"机器之心"`,
		`"related_paths":[{"id":1,"title":"零基础入门 AI","slug":"ai-basics","note":"入门必备"}]`,
		`"related_chapters":[{"id":4,"path_id":1,"path_title":"零基础入门 AI","title":"第 1 章","order_index":1,"note":"主用工具"}]`,
		`"related_tools":[{"id":2,"name":"Claude","slug":"claude"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("detail JSON missing %s: %s", want, body)
		}
	}
	for _, forbidden := range []string{`"popularity"`, `"is_favorited"`, `"profession_chips"`} {
		if strings.Contains(body, forbidden) {
			t.Errorf("anonymous detail JSON must not contain %s: %s", forbidden, body)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 匿名共 5 条 SQL（无 favorites）
	}
}

// 登录详情：第 6 条 favorites 查询 → is_favorited true。
func TestToolDetailLoggedInIsFavorited(t *testing.T) {
	svc, mock := newUnorderedToolServiceMock(t)
	expectDetailMain(mock, "chatgpt", detailTwoRows())
	expectDetailExtras(mock, 1)
	mock.ExpectQuery(regexp.QuoteMeta(svcFavSQL)).WithArgs("user-1", "1").
		WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))

	res, err := svc.ToolDetail(context.Background(), "chatgpt", "user-1")
	if err != nil {
		t.Fatalf("ToolDetail: %v", err)
	}
	raw, err := json.Marshal(ToToolDetailView(res, 1))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"is_favorited":true`) {
		t.Errorf("logged-in detail JSON should contain is_favorited=true: %s", raw)
	}
	if strings.Contains(string(raw), `"popularity"`) {
		t.Errorf("detail JSON must not contain popularity")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 登录共 6 条 SQL
	}
}

// 登录但未收藏 → is_favorited false（键存在，boolean）。
func TestToolDetailLoggedInNotFavorited(t *testing.T) {
	svc, mock := newUnorderedToolServiceMock(t)
	expectDetailMain(mock, "chatgpt", detailTwoRows())
	expectDetailExtras(mock, 1)
	mock.ExpectQuery(regexp.QuoteMeta(svcFavSQL)).WithArgs("user-1", "1").
		WillReturnRows(sqlmock.NewRows([]string{"1"}))

	res, err := svc.ToolDetail(context.Background(), "chatgpt", "user-1")
	if err != nil {
		t.Fatalf("ToolDetail: %v", err)
	}
	raw, _ := json.Marshal(ToToolDetailView(res, 1))
	if !strings.Contains(string(raw), `"is_favorited":false`) {
		t.Errorf("logged-in detail JSON should contain is_favorited=false: %s", raw)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 不存在 / 下线 / 已删 → *types.APIError{404, "tool not found"}；不发关联查询。
func TestToolDetailNotFound(t *testing.T) {
	svc, mock := newUnorderedToolServiceMock(t)
	mock.ExpectQuery(regexp.QuoteMeta(svcDetailSelect + svcDetailSlugFrom)).
		WithArgs("offline-tool").
		WillReturnRows(sqlmock.NewRows(svcDetailColumns))

	res, err := svc.ToolDetail(context.Background(), "offline-tool", "")
	if res != nil {
		t.Errorf("res = %+v, want nil", res)
	}
	var apiErr *types.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 404 || apiErr.Message != "tool not found" {
		t.Fatalf("err = %v, want *APIError{404, tool not found}", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 单区块失败降级：related_professions / paths 失败 → 对应区块 []，articles/tools 正常，详情仍成功。
func TestToolDetailDegradesSingleBlock(t *testing.T) {
	svc, mock := newUnorderedToolServiceMock(t)
	expectDetailMain(mock, "chatgpt", detailTwoRows())
	mock.ExpectQuery(regexp.QuoteMeta(svcProfSQL)).WithArgs(uint(1)).WillReturnError(errors.New("query failed"))
	mock.ExpectQuery(regexp.QuoteMeta(svcArticleSQL)).WithArgs(uint(1), 5).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "source_name", "published_at"}).
			AddRow(30519, "OpenAI 发布新模型", "机器之心", time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)))
	mock.ExpectQuery(regexp.QuoteMeta(svcPathSQL)).WithArgs(uint(1)).WillReturnError(errors.New("query failed"))
	mock.ExpectQuery(regexp.QuoteMeta(svcToolsSQL)).WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "pricing_model", "relation_type", "note"}).
			AddRow(2, "Claude", "claude", "🧠", "desc", "freemium", "alternative", "note"))

	res, err := svc.ToolDetail(context.Background(), "chatgpt", "")
	if err != nil {
		t.Fatalf("ToolDetail should not fail on single block error: %v", err)
	}
	raw, _ := json.Marshal(ToToolDetailView(res, 0))
	body := string(raw)
	for _, want := range []string{`"related_professions":[]`, `"related_paths":[]`, `"related_chapters":[]`, `"related_articles":[{"id":30519`, `"related_tools":[{"id":2`} {
		if !strings.Contains(body, want) {
			t.Errorf("degraded JSON missing %s: %s", want, body)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// id/:id：同详情字段变化（is_online/tags/tag_slugs/is_favorited），但不返回任何 related_*、profession_chips、popularity。
func TestToolDetailByIDAnonymous(t *testing.T) {
	svc, mock := newUnorderedToolServiceMock(t)
	mock.ExpectQuery(regexp.QuoteMeta(svcDetailSelect + svcDetailIDFrom)).
		WithArgs(uint(3)).
		WillReturnRows(sqlmock.NewRows(svcDetailColumns).AddRow(svcDetailRow(3, "notion-ai")...))

	res, err := svc.ToolDetailByID(context.Background(), 3, "")
	if err != nil {
		t.Fatalf("ToolDetailByID: %v", err)
	}
	if res.Tool.ID != 3 || !res.Tool.IsOnline || len(res.Tool.TagSlugs) != 2 {
		t.Errorf("unexpected tool: %+v", res.Tool)
	}
	raw, _ := json.Marshal(ToToolByIDView(res, 0))
	body := string(raw)
	for _, want := range []string{`"is_online":true`, `"category_name":"写作类"`, `"pricing_model":"freemium"`, `"use_cases":["文案写作"]`, `"hot_rank":19`, `"aliases":["GPT"]`, `"tags":["大语言模型","对话"]`, `"tag_slugs":["llm","chat"]`} {
		if !strings.Contains(body, want) {
			t.Errorf("by-id JSON missing %s: %s", want, body)
		}
	}
	for _, forbidden := range []string{`"related_`, `"popularity"`, `"is_favorited"`, `"profession_chips"`} {
		if strings.Contains(body, forbidden) {
			t.Errorf("by-id JSON must not contain %s: %s", forbidden, body)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 仅 1 条 SQL，无关联查询、无 favorites
	}
}

// id/:id 登录：+1 条 favorites → is_favorited 键存在。
func TestToolDetailByIDLoggedIn(t *testing.T) {
	svc, mock := newUnorderedToolServiceMock(t)
	mock.ExpectQuery(regexp.QuoteMeta(svcDetailSelect + svcDetailIDFrom)).
		WithArgs(uint(3)).
		WillReturnRows(sqlmock.NewRows(svcDetailColumns).AddRow(svcDetailRow(3, "notion-ai")...))
	mock.ExpectQuery(regexp.QuoteMeta(svcFavSQL)).WithArgs("user-1", "3").
		WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))

	res, err := svc.ToolDetailByID(context.Background(), 3, "user-1")
	if err != nil {
		t.Fatalf("ToolDetailByID: %v", err)
	}
	raw, _ := json.Marshal(ToToolByIDView(res, 1))
	body := string(raw)
	if !strings.Contains(body, `"is_favorited":true`) {
		t.Errorf("by-id logged-in JSON missing is_favorited=true: %s", body)
	}
	if strings.Contains(body, `"related_`) {
		t.Errorf("by-id JSON must not contain related_*: %s", body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// id/:id 不存在 / 下线 / 已删（如 id=20）→ 404 APIError。
func TestToolDetailByIDNotFound(t *testing.T) {
	svc, mock := newUnorderedToolServiceMock(t)
	mock.ExpectQuery(regexp.QuoteMeta(svcDetailSelect + svcDetailIDFrom)).
		WithArgs(uint(20)).
		WillReturnRows(sqlmock.NewRows(svcDetailColumns))

	res, err := svc.ToolDetailByID(context.Background(), 20, "user-1")
	if res != nil {
		t.Errorf("res = %+v, want nil", res)
	}
	var apiErr *types.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 404 || apiErr.Message != "tool not found" {
		t.Fatalf("err = %v, want *APIError{404, tool not found}", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 404 时不查 favorites
	}
}
