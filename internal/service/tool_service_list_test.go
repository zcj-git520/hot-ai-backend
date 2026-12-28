package service

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"hot-ai-backend/internal/repository"
)

const svcListSelect = "SELECT tools.id, tools.name, tools.slug, tools.icon, tools.description, " +
	"tools.official_url, tools.documentation_url, tools.pricing, tools.pricing_description, " +
	"tools.category_id, COALESCE(tc.name, '') AS category_name, tools.difficulty, " +
	"tools.rating, tools.review_count, tools.view_count, tools.featured, tools.status, " +
	"tools.external_id, tools.created_by, tools.updated_by, tools.created_at, tools.updated_at, " +
	"tools.deleted_at, tools.is_online, tools.access_level, " +
	"COALESCE(tools.pricing_model, '') AS pricing_model, tools.use_cases, tools.hot_rank, tools.aliases"

const svcListFrom = " FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE " +
	"tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1"

var svcListColumns = []string{
	"id", "name", "slug", "icon", "description", "official_url", "documentation_url", "pricing", "pricing_description",
	"category_id", "category_name", "difficulty", "rating", "review_count", "view_count", "featured", "status",
	"external_id", "created_by", "updated_by", "created_at", "updated_at", "deleted_at", "is_online", "access_level",
	"pricing_model", "use_cases", "hot_rank", "aliases",
}

func newToolServiceMock(t *testing.T) (*ToolService, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return NewToolService(repository.NewToolRepository(sqlDB)), mock
}

func svcToolRow(id int, slug string) []driver.Value {
	now := time.Date(2026, 11, 16, 15, 19, 34, 0, time.UTC)
	return []driver.Value{
		id, "Name-" + slug, slug, "🤖", "desc", "https://o", "https://d", `{"price":"$10"}`, "定价说明",
		1, "写作类", "beginner", 0.0, 0, 0, true, 1,
		nil, "system", nil, now, now, nil, true, 2,
		"freemium", `["文案写作"]`, 19, `["GPT"]`,
	}
}

// expectToolListBase 期望 count + list 两条 SQL（排序固定写死 hot_rank DESC）。
func expectToolListBase(mock sqlmock.Sqlmock, rows *sqlmock.Rows, pageSize, offset int) {
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM tools WHERE tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1")).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(regexp.QuoteMeta(svcListSelect+svcListFrom+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs(pageSize, int64(offset)).
		WillReturnRows(rows)
}

func expectTagsAndChips(mock sqlmock.Sqlmock, withFavorites bool) {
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
	if withFavorites {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT target_id FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id IN (?,?)")).
			WithArgs("user-1", "1", "2").
			WillReturnRows(sqlmock.NewRows([]string{"target_id"}).AddRow("1"))
	}
}

func twoToolRows() *sqlmock.Rows {
	return sqlmock.NewRows(svcListColumns).
		AddRow(svcToolRow(1, "chatgpt")...).
		AddRow(svcToolRow(2, "claude")...)
}

// 匿名列表：count + list + tags + chips = 4 条 SQL（无 favorites）；tags/tag_slugs 按位等长；chips 截前 3；JSON 不含 is_favorited / popularity。
func TestToolListAnonymous(t *testing.T) {
	svc, mock := newToolServiceMock(t)
	expectToolListBase(mock, twoToolRows(), 20, 0)
	expectTagsAndChips(mock, false)

	tools, total, err := svc.ToolList(context.Background(), ToolListQuery{}, "")
	if err != nil {
		t.Fatalf("ToolList: %v", err)
	}
	if total != 2 || len(tools) != 2 {
		t.Fatalf("total=%d len=%d", total, len(tools))
	}

	t0, t1 := tools[0], tools[1]
	if len(t0.Tags) != 2 || len(t0.TagSlugs) != 2 || t0.Tags[0] != "大语言模型" || t0.TagSlugs[0] != "llm" || t0.Tags[1] != "对话" || t0.TagSlugs[1] != "chat" {
		t.Errorf("tags/tag_slugs mismatch: tags=%v slugs=%v", t0.Tags, t0.TagSlugs)
	}
	if len(t0.ProfessionChips) != 3 {
		t.Errorf("profession_chips len = %d, want 3 (≤3)", len(t0.ProfessionChips))
	}
	if t0.ProfessionChips[0].Name != "设计师" || t0.ProfessionChips[2].ID != 3 {
		t.Errorf("profession_chips = %+v", t0.ProfessionChips)
	}
	if t0.IsFavorited != nil {
		t.Errorf("anonymous IsFavorited should be nil")
	}
	if len(t1.Tags) != 1 || t1.TagSlugs[0] != "writing" {
		t.Errorf("tool2 tags = %v / %v", t1.Tags, t1.TagSlugs)
	}
	if t1.ProfessionChips == nil || len(t1.ProfessionChips) != 0 {
		t.Errorf("tool2 profession_chips should be non-nil []: %#v", t1.ProfessionChips)
	}

	raw, err := json.Marshal(ToolListView(tools, 0))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(raw)
	for _, want := range []string{`"category_name":"写作类"`, `"pricing_model":"freemium"`, `"use_cases":["文案写作"]`, `"hot_rank":19`, `"aliases":["GPT"]`, `"tag_slugs":["llm","chat"]`, `"profession_chips":[`} {
		if !strings.Contains(body, want) {
			t.Errorf("JSON missing %s: %s", want, body)
		}
	}
	for _, forbidden := range []string{`"is_favorited"`, `"popularity"`} {
		if strings.Contains(body, forbidden) {
			t.Errorf("anonymous JSON must not contain %s: %s", forbidden, body)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 登录列表：再 +1 条 favorites 批量查询（共 5 条）；每项含 is_favorited（true/false），已收藏的为 true。
func TestToolListLoggedInIsFavorited(t *testing.T) {
	svc, mock := newToolServiceMock(t)
	expectToolListBase(mock, twoToolRows(), 20, 0)
	expectTagsAndChips(mock, true)

	tools, _, err := svc.ToolList(context.Background(), ToolListQuery{}, "user-1")
	if err != nil {
		t.Fatalf("ToolList: %v", err)
	}
	if tools[0].IsFavorited == nil || !*tools[0].IsFavorited {
		t.Errorf("tool 1 should be favorited")
	}
	if tools[1].IsFavorited == nil || *tools[1].IsFavorited {
		t.Errorf("tool 2 should be is_favorited=false (non-nil pointer)")
	}

	raw, err := json.Marshal(ToolListView(tools, 1))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(raw)
	if !strings.Contains(body, `"is_favorited":true`) || !strings.Contains(body, `"is_favorited":false`) {
		t.Errorf("logged-in JSON should contain is_favorited true/false: %s", body)
	}
	if strings.Contains(body, `"popularity"`) {
		t.Errorf("JSON must not contain popularity: %s", body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 归一化：zero-value query → page=1/page_size=20/sort hot/order desc（name 缺省 asc）；page_size 上限 100。
func TestToolListNormalizesDefaults(t *testing.T) {
	svc, mock := newToolServiceMock(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM tools WHERE tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1")).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta(svcListSelect+svcListFrom+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs(100, int64(0)).
		WillReturnRows(sqlmock.NewRows(svcListColumns))

	tools, total, err := svc.ToolList(context.Background(), ToolListQuery{SortBy: "popularity", Page: 0, PageSize: 500}, "")
	if err != nil {
		t.Fatalf("ToolList: %v", err)
	}
	if total != 0 || len(tools) != 0 || tools == nil {
		t.Errorf("empty list should be non-nil empty slice: %#v total=%d", tools, total)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 空列表时不应再发 tags/chips/favorites 查询
	}
}

// 空结果：只有 count + list 两条 SQL，不查 tags/chips/favorites。
func TestToolListEmptyResultSkipsExtras(t *testing.T) {
	svc, mock := newToolServiceMock(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM tools WHERE tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1 AND tools.pricing_model = ?")).
		WithArgs("paid").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta(svcListSelect+svcListFrom+" AND tools.pricing_model = ? ORDER BY tools.name ASC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs("paid", 20, int64(0)).
		WillReturnRows(sqlmock.NewRows(svcListColumns))

	tools, total, err := svc.ToolList(context.Background(), ToolListQuery{PricingModel: "paid", SortBy: "name", Page: 1, PageSize: 20}, "user-1")
	if err != nil {
		t.Fatalf("ToolList: %v", err)
	}
	if total != 0 || len(tools) != 0 {
		t.Errorf("total=%d len=%d", total, len(tools))
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}
