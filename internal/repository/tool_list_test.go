package repository

import (
	"database/sql"
	"database/sql/driver"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

const testToolsListSelect = "SELECT tools.id, tools.name, tools.slug, tools.icon, tools.description, " +
	"tools.official_url, tools.documentation_url, tools.pricing, tools.pricing_description, " +
	"tools.category_id, COALESCE(tc.name, '') AS category_name, tools.difficulty, " +
	"tools.rating, tools.review_count, tools.view_count, tools.featured, tools.status, " +
	"tools.external_id, tools.created_by, tools.updated_by, tools.created_at, tools.updated_at, " +
	"tools.deleted_at, tools.is_online, tools.access_level, " +
	"COALESCE(tools.pricing_model, '') AS pricing_model, tools.use_cases, tools.hot_rank, tools.aliases"

const testToolsBaseWhere = "tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1"

var testToolListColumns = []string{
	"id", "name", "slug", "icon", "description", "official_url", "documentation_url", "pricing", "pricing_description",
	"category_id", "category_name", "difficulty", "rating", "review_count", "view_count", "featured", "status",
	"external_id", "created_by", "updated_by", "created_at", "updated_at", "deleted_at", "is_online", "access_level",
	"pricing_model", "use_cases", "hot_rank", "aliases",
}

func newToolRepoMock(t *testing.T) (*ToolRepository, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewToolRepository(db), mock
}

func toolListCountExpect(mock sqlmock.Sqlmock, whereSQL string, args ...interface{}) {
	q := mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM tools WHERE " + whereSQL))
	if len(args) > 0 {
		vals := make([]driver.Value, len(args))
		for i, a := range args {
			vals[i] = a
		}
		q.WithArgs(vals...)
	}
	q.WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
}

func toolListRow(id int, slug string, useCases, aliases interface{}) []driver.Value {
	now := time.Date(2026, 11, 16, 15, 19, 34, 0, time.UTC)
	return []driver.Value{
		id, "Name-" + slug, slug, "🤖", "desc", "https://o", "https://d", `{"price":"$10"}`, "定价说明",
		1, "写作类", "beginner", 0.0, 0, 0, true, 1,
		nil, "system", nil, now, now, nil, true, 2,
		"freemium", useCases, 19, aliases,
	}
}

// 列表基础：默认 hot 排序 + 固定在线过滤 + 新列扫描（use_cases/aliases → []string；NULL → []）。
func TestGetToolsDefaultsAndScan(t *testing.T) {
	repo, mock := newToolRepoMock(t)

	toolListCountExpect(mock, testToolsBaseWhere)
	mock.ExpectQuery(regexp.QuoteMeta(
		testToolsListSelect+" FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE "+
			testToolsBaseWhere+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs(20, int64(0)).
		WillReturnRows(sqlmock.NewRows(testToolListColumns).
			AddRow(toolListRow(1, "chatgpt", `["文案写作","学习答疑"]`, `["GPT","ChatGPT"]`)...).
			AddRow(toolListRow(2, "claude", nil, `null`)...))

	tools, total, err := repo.GetTools(ToolListQuery{SortBy: "hot", Order: "desc", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("GetTools: %v", err)
	}
	if total != 1 || len(tools) != 2 {
		t.Fatalf("total=%d len=%d", total, len(tools))
	}
	t0 := tools[0]
	if t0.ID != 1 || t0.Name != "Name-chatgpt" || t0.CategoryName != "写作类" || t0.PricingModel != "freemium" || t0.HotRank != 19 {
		t.Errorf("unexpected tool fields: %+v", t0)
	}
	if len(t0.UseCases) != 2 || t0.UseCases[0] != "文案写作" || t0.UseCases[1] != "学习答疑" {
		t.Errorf("use_cases = %#v", t0.UseCases)
	}
	if len(t0.Aliases) != 2 || t0.Aliases[0] != "GPT" {
		t.Errorf("aliases = %#v", t0.Aliases)
	}
	if t0.Pricing != `{"price":"$10"}` || t0.Icon != "🤖" || !t0.IsOnline || t0.AccessLevel != 2 {
		t.Errorf("scan mismatch: %+v", t0)
	}
	if t0.Tags == nil || len(t0.Tags) != 0 || t0.TagSlugs == nil || t0.ProfessionChips == nil {
		t.Errorf("Tags/TagSlugs/ProfessionChips should be non-nil empty: %#v %#v %#v", t0.Tags, t0.TagSlugs, t0.ProfessionChips)
	}
	if t0.IsFavorited != nil {
		t.Errorf("IsFavorited should stay nil from repo, got %v", *t0.IsFavorited)
	}
	// 第 2 行：use_cases NULL / aliases JSON null → 都必须是 []（非 nil）
	if tools[1].UseCases == nil || len(tools[1].UseCases) != 0 {
		t.Errorf("NULL use_cases should be []: %#v", tools[1].UseCases)
	}
	if tools[1].Aliases == nil || len(tools[1].Aliases) != 0 {
		t.Errorf("null aliases should be []: %#v", tools[1].Aliases)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// is_free：true → pricing_model IN ('free','freemium')；false → IN ('paid','opensource')；不再拼不存在的 is_free 列。
func TestGetToolsIsFreeMapping(t *testing.T) {
	cases := []struct {
		name string
		free bool
		cond string
	}{
		{"true", true, "tools.pricing_model IN ('free','freemium')"},
		{"false", false, "tools.pricing_model IN ('paid','opensource')"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock := newToolRepoMock(t)
			free := tc.free
			where := testToolsBaseWhere + " AND " + tc.cond
			toolListCountExpect(mock, where)
			mock.ExpectQuery(regexp.QuoteMeta(
				testToolsListSelect+" FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE "+
					where+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
				WithArgs(20, int64(0)).
				WillReturnRows(sqlmock.NewRows(testToolListColumns))

			tools, total, err := repo.GetTools(ToolListQuery{IsFree: &free, SortBy: "hot", Order: "desc", Page: 1, PageSize: 20})
			if err != nil {
				t.Fatalf("GetTools: %v", err)
			}
			if total != 1 || len(tools) != 0 {
				t.Errorf("total=%d len=%d", total, len(tools))
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}
}

// 过滤组合：category_id + pricing_model + difficulty + min_rating（count 与 list 共用同一 WHERE 与参数）。
func TestGetToolsFiltersCombined(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	cat := 1
	minRating := 4.5
	where := testToolsBaseWhere +
		" AND tools.category_id = ? AND tools.pricing_model = ? AND tools.difficulty = ? AND tools.rating >= ?"
	toolListCountExpect(mock, where, cat, "paid", "advanced", minRating)
	mock.ExpectQuery(regexp.QuoteMeta(
		testToolsListSelect+" FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE "+
			where+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs(cat, "paid", "advanced", minRating, 20, int64(0)).
		WillReturnRows(sqlmock.NewRows(testToolListColumns))

	if _, _, err := repo.GetTools(ToolListQuery{
		CategoryID: &cat, PricingModel: "paid", Difficulty: "advanced", MinRating: &minRating,
		SortBy: "hot", Order: "desc", Page: 1, PageSize: 20,
	}); err != nil {
		t.Fatalf("GetTools: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// category_id 合法整数按精确匹配过滤：0 → category_id = 0（未分类）；负数 → 恒假（INT UNSIGNED 列不与负数比较）。
func TestGetToolsCategoryIDEdgeValues(t *testing.T) {
	zero := 0
	repo, mock := newToolRepoMock(t)
	where := testToolsBaseWhere + " AND tools.category_id = ?"
	toolListCountExpect(mock, where, zero)
	mock.ExpectQuery(regexp.QuoteMeta(
		testToolsListSelect+" FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE "+
			where+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs(zero, 20, int64(0)).
		WillReturnRows(sqlmock.NewRows(testToolListColumns))
	if _, _, err := repo.GetTools(ToolListQuery{CategoryID: &zero, SortBy: "hot", Order: "desc", Page: 1, PageSize: 20}); err != nil {
		t.Fatalf("GetTools category_id=0: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}

	neg := -1
	repo2, mock2 := newToolRepoMock(t)
	whereNeg := testToolsBaseWhere + " AND 1 = 0"
	toolListCountExpect(mock2, whereNeg)
	mock2.ExpectQuery(regexp.QuoteMeta(
		testToolsListSelect+" FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE "+
			whereNeg+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs(20, int64(0)).
		WillReturnRows(sqlmock.NewRows(testToolListColumns))
	if _, _, err := repo2.GetTools(ToolListQuery{CategoryID: &neg, SortBy: "hot", Order: "desc", Page: 1, PageSize: 20}); err != nil {
		t.Fatalf("GetTools category_id=-1: %v", err)
	}
	if err := mock2.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// tag 取 tool_tags.slug（EXISTS 子查询）；search 匹配 name/description/aliases/标签(name|slug)，LIKE 通配符按字面转义。
func TestGetToolsTagAndSearch(t *testing.T) {
	repo, mock := newToolRepoMock(t)

	tagCond := "EXISTS (SELECT 1 FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id AND tt.slug = ?)"
	searchCond := "(tools.name LIKE ? ESCAPE '!' OR tools.description LIKE ? ESCAPE '!' " +
		"OR CONVERT(tools.aliases USING utf8mb4) COLLATE utf8mb4_unicode_ci LIKE ? ESCAPE '!' " +
		"OR EXISTS (SELECT 1 FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id AND (tt.name LIKE ? ESCAPE '!' OR tt.slug LIKE ? ESCAPE '!')))"
	where := testToolsBaseWhere + " AND " + tagCond + " AND " + searchCond
	pattern := "%a!%b!_c!!d%"
	toolListCountExpect(mock, where, "llm", pattern, pattern, pattern, pattern, pattern)
	mock.ExpectQuery(regexp.QuoteMeta(
		testToolsListSelect+" FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE "+
			where+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs("llm", pattern, pattern, pattern, pattern, pattern, 20, int64(0)).
		WillReturnRows(sqlmock.NewRows(testToolListColumns))

	if _, _, err := repo.GetTools(ToolListQuery{Tag: "llm", Search: "a%b_c!d", SortBy: "hot", Order: "desc", Page: 1, PageSize: 20}); err != nil {
		t.Fatalf("GetTools: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 排序：hot/popularity(=hot) → hot_rank；name 缺省 asc；created_at / rating → created_at；tiebreaker 恒 id DESC；order 反转主键。
func TestGetToolsOrderBy(t *testing.T) {
	cases := []struct {
		name   string
		sortBy string
		order  string
		want   string
	}{
		{"hot desc", "hot", "desc", "tools.hot_rank DESC, tools.id DESC"},
		{"hot asc", "hot", "asc", "tools.hot_rank ASC, tools.id DESC"},
		{"name asc", "name", "asc", "tools.name ASC, tools.id DESC"},
		{"name desc", "name", "desc", "tools.name DESC, tools.id DESC"},
		{"created_at desc", "created_at", "desc", "tools.created_at DESC, tools.id DESC"},
		{"created_at asc", "created_at", "asc", "tools.created_at ASC, tools.id DESC"},
		{"rating = latest", "rating", "desc", "tools.created_at DESC, tools.id DESC"},
		{"default fallback hot", "unknown", "desc", "tools.hot_rank DESC, tools.id DESC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock := newToolRepoMock(t)
			toolListCountExpect(mock, testToolsBaseWhere)
			mock.ExpectQuery(regexp.QuoteMeta(
				testToolsListSelect+" FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE "+
					testToolsBaseWhere+" ORDER BY "+tc.want+" LIMIT ? OFFSET ?")).
				WithArgs(20, int64(0)).
				WillReturnRows(sqlmock.NewRows(testToolListColumns))
			if _, _, err := repo.GetTools(ToolListQuery{SortBy: tc.sortBy, Order: tc.order, Page: 1, PageSize: 20}); err != nil {
				t.Fatalf("GetTools: %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}
}

// 分页：offset = (page-1)*page_size；page_size 上限 100（防越界兜底）。
func TestGetToolsPagination(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	toolListCountExpect(mock, testToolsBaseWhere)
	mock.ExpectQuery(regexp.QuoteMeta(
		testToolsListSelect+" FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE "+
			testToolsBaseWhere+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs(5, int64(5)).
		WillReturnRows(sqlmock.NewRows(testToolListColumns))
	if _, _, err := repo.GetTools(ToolListQuery{SortBy: "hot", Order: "desc", Page: 2, PageSize: 5}); err != nil {
		t.Fatalf("GetTools page 2: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}

	repo2, mock2 := newToolRepoMock(t)
	toolListCountExpect(mock2, testToolsBaseWhere)
	mock2.ExpectQuery(regexp.QuoteMeta(
		testToolsListSelect+" FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE "+
			testToolsBaseWhere+" ORDER BY tools.hot_rank DESC, tools.id DESC LIMIT ? OFFSET ?")).
		WithArgs(100, int64(0)).
		WillReturnRows(sqlmock.NewRows(testToolListColumns))
	if _, _, err := repo2.GetTools(ToolListQuery{SortBy: "hot", Order: "desc", Page: 1, PageSize: 500}); err != nil {
		t.Fatalf("GetTools clamp: %v", err)
	}
	if err := mock2.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// T7：categories 只返回有在线工具的分类，带 tool_count（JOIN tools 过滤在线 + GROUP BY + COUNT(*)）。
func TestGetCategoriesWithToolCount(t *testing.T) {
	repo, mock := newToolRepoMock(t)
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
			AddRow(2, "图像类", "image", "🎨", nil, 2, true, 1, now, now, nil, 4))

	cats, err := repo.GetCategories()
	if err != nil {
		t.Fatalf("GetCategories: %v", err)
	}
	if len(cats) != 2 {
		t.Fatalf("len(cats) = %d, want 2（0 工具分类不返回由 SQL JOIN 保证）", len(cats))
	}
	if cats[0].ID != 1 || cats[0].ToolCount != 6 || cats[1].ToolCount != 4 || cats[1].Description != "" {
		t.Errorf("unexpected categories: %+v", cats)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 批量标签：按 tag_id ASC 顺序返回 name+slug（tags 与 tag_slugs 按位对应）。
func TestGetToolTagsBatch(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := "SELECT tr.tool_id, tt.name, tt.slug FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id IN (?,?) ORDER BY tr.tool_id ASC, tr.tag_id ASC"
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(1), uint(2)).
		WillReturnRows(sqlmock.NewRows([]string{"tool_id", "name", "slug"}).
			AddRow(1, "大语言模型", "llm").
			AddRow(1, "对话", "chat").
			AddRow(2, "写作", "writing"))

	got, err := repo.GetToolTagsBatch([]uint{1, 2})
	if err != nil {
		t.Fatalf("GetToolTagsBatch: %v", err)
	}
	if len(got[1]) != 2 || got[1][0].Name != "大语言模型" || got[1][0].Slug != "llm" || got[1][1].Slug != "chat" {
		t.Errorf("tool 1 tags = %+v", got[1])
	}
	if len(got[2]) != 1 || got[2][0].Slug != "writing" {
		t.Errorf("tool 2 tags = %+v", got[2])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}

	// 空列表不查库
	empty, err := repo.GetToolTagsBatch(nil)
	if err != nil || len(empty) != 0 {
		t.Errorf("empty result = %v, err=%v", empty, err)
	}
}

// 批量 profession_chips：JOIN professions 且 p.status=1；每工具最多 limit 个（截前 3）。
func TestGetToolProfessionChipsBatch(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := "SELECT ptr.tool_id, p.id, p.name, p.slug, p.risk_level, p.risk_score, ptr.scene_label, ptr.reason " +
		"FROM profession_tool_relation ptr JOIN professions p ON p.id = ptr.profession_id " +
		"WHERE ptr.tool_id IN (?) AND p.status = 1 " +
		"ORDER BY ptr.tool_id ASC, ptr.sort_order ASC, ptr.id ASC"
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows([]string{"tool_id", "id", "name", "slug", "risk_level", "risk_score", "scene_label", "reason"}).
			AddRow(1, 1, "设计师", "designer", "high", 75, "设计出图", "reason1").
			AddRow(1, 2, "程序员", "programmer", "medium", 55, "日常编码", "reason2").
			AddRow(1, 3, "运营专员", "operator", "high", 70, "活动文案", "reason3").
			AddRow(1, 4, "产品经理", "pm", "medium", 60, "需求文档", "reason4"))

	got, err := repo.GetToolProfessionChipsBatch([]uint{1}, 3)
	if err != nil {
		t.Fatalf("GetToolProfessionChipsBatch: %v", err)
	}
	chips := got[1]
	if len(chips) != 3 {
		t.Fatalf("chips len = %d, want 3 (limit)", len(chips))
	}
	c0 := chips[0]
	if c0.ID != 1 || c0.Name != "设计师" || c0.Slug != "designer" || c0.RiskLevel != "high" || c0.RiskScore != 75 ||
		c0.SceneLabel != "设计出图" || c0.Reason != "reason1" {
		t.Errorf("chip[0] = %+v", c0)
	}
	if chips[2].ID != 3 {
		t.Errorf("chip[2].ID = %d, want 3", chips[2].ID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 批量收藏：type='tool'，target_id 为 tools.id 字符串；userID 为空时不查库。
func TestGetFavoriteToolIDs(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := "SELECT target_id FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id IN (?,?)"
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs("user-1", "1", "2").
		WillReturnRows(sqlmock.NewRows([]string{"target_id"}).AddRow("2").AddRow("not-a-number"))

	got, err := repo.GetFavoriteToolIDs("user-1", []uint{1, 2})
	if err != nil {
		t.Fatalf("GetFavoriteToolIDs: %v", err)
	}
	if !got[2] || got[1] || len(got) != 1 {
		t.Errorf("favorites = %v, want only 2", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}

	anon, err := repo.GetFavoriteToolIDs("", []uint{1})
	if err != nil || len(anon) != 0 {
		t.Errorf("anonymous favorites = %v, err=%v", anon, err)
	}
}

// 扫描容错：use_cases/aliases 非法 JSON 不应让整行失败，回落为 []。
func TestParseJSONStringArray(t *testing.T) {
	cases := []struct {
		raw  sql.NullString
		want int
	}{
		{sql.NullString{}, 0},
		{sql.NullString{String: "null", Valid: true}, 0},
		{sql.NullString{String: "[]", Valid: true}, 0},
		{sql.NullString{String: `["a","b"]`, Valid: true}, 2},
		{sql.NullString{String: `{"not":"array"}`, Valid: true}, 0},
		{sql.NullString{String: `not-json`, Valid: true}, 0},
	}
	for _, tc := range cases {
		got := parseJSONStringArray(tc.raw)
		if got == nil {
			t.Errorf("parseJSONStringArray(%q) returned nil, want non-nil slice", tc.raw.String)
		}
		if len(got) != tc.want {
			t.Errorf("parseJSONStringArray(%q) = %v, want len %d", tc.raw.String, got, tc.want)
		}
	}
	if p := escapeLikePattern("a%b_c!d"); !strings.Contains(p, "!%") || !strings.Contains(p, "!_") || !strings.Contains(p, "!!") {
		t.Errorf("escapeLikePattern = %q", p)
	}
}
