package repository

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

// T6 详情主查询 SELECT 列（= 与列表同口径 29 列 + 主查询内联的 tags/tag_slugs 两个 GROUP_CONCAT 子查询）。
const testToolDetailSelect = testToolsListSelect + ", " +
	"(SELECT GROUP_CONCAT(tt.name ORDER BY tr.tag_id ASC SEPARATOR '\\t') FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id) AS tag_names, " +
	"(SELECT GROUP_CONCAT(tt.slug ORDER BY tr.tag_id ASC SEPARATOR '\\t') FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id) AS tag_slugs"

const testToolDetailFrom = " FROM tools LEFT JOIN tool_categories tc ON tc.id = tools.category_id WHERE "

var testToolDetailColumns = append(append([]string{}, testToolListColumns...), "tag_names", "tag_slugs")

func toolDetailRow(id int, slug string, tagNames, tagSlugs interface{}) []driver.Value {
	row := toolListRow(id, slug, `["文案写作","学习答疑"]`, `["GPT","ChatGPT"]`)
	return append(row, tagNames, tagSlugs)
}

// newUnorderedToolRepoMock 并发 extras 查询用：sqlmock 允许期望不按注册顺序匹配。
func newUnorderedToolRepoMock(t *testing.T) (*ToolRepository, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = db.Close() })
	return NewToolRepository(db), mock
}

// 详情主查询（slug）：在线过滤 + is_online/pricing_model/use_cases/hot_rank/aliases/tags/tag_slugs；
// 不读旧 popularity/tags 列；无 view_count UPDATE 副作用。
func TestGetToolDetailBySlug(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := testToolDetailSelect + testToolDetailFrom +
		"tools.slug = ? AND tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL LIMIT 1"
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs("chatgpt").
		WillReturnRows(sqlmock.NewRows(testToolDetailColumns).
			AddRow(toolDetailRow(1, "chatgpt", "大语言模型\t对话\t写作", "llm\tchat\twriting")...))

	tool, err := repo.GetToolDetailBySlug("chatgpt")
	if err != nil {
		t.Fatalf("GetToolDetailBySlug: %v", err)
	}
	if tool.ID != 1 || tool.Slug != "chatgpt" || tool.CategoryName != "写作类" || tool.PricingModel != "freemium" || tool.HotRank != 19 {
		t.Errorf("unexpected tool fields: %+v", tool)
	}
	if !tool.IsOnline {
		t.Errorf("is_online should be true")
	}
	if len(tool.Tags) != 3 || len(tool.TagSlugs) != 3 ||
		tool.Tags[0] != "大语言模型" || tool.TagSlugs[0] != "llm" ||
		tool.Tags[1] != "对话" || tool.TagSlugs[1] != "chat" ||
		tool.Tags[2] != "写作" || tool.TagSlugs[2] != "writing" {
		t.Errorf("tags/tag_slugs = %v / %v", tool.Tags, tool.TagSlugs)
	}
	if len(tool.UseCases) != 2 || tool.UseCases[0] != "文案写作" || len(tool.Aliases) != 2 || tool.Aliases[0] != "GPT" {
		t.Errorf("use_cases/aliases = %v / %v", tool.UseCases, tool.Aliases)
	}
	if tool.IsFavorited != nil {
		t.Errorf("IsFavorited should stay nil from repo")
	}
	if tool.ProfessionChips == nil || len(tool.ProfessionChips) != 0 {
		t.Errorf("ProfessionChips should be non-nil empty: %#v", tool.ProfessionChips)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 只应发 1 条 SELECT（无 UPDATE、无额外查询）
	}
}

// 无标签（GROUP_CONCAT 返回 NULL）→ tags / tag_slugs 均为非 nil 空数组。
func TestGetToolDetailBySlugNoTags(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := testToolDetailSelect + testToolDetailFrom +
		"tools.slug = ? AND tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL LIMIT 1"
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs("qa-tool").
		WillReturnRows(sqlmock.NewRows(testToolDetailColumns).
			AddRow(toolDetailRow(99, "qa-tool", nil, nil)...))

	tool, err := repo.GetToolDetailBySlug("qa-tool")
	if err != nil {
		t.Fatalf("GetToolDetailBySlug: %v", err)
	}
	if tool.Tags == nil || len(tool.Tags) != 0 || tool.TagSlugs == nil || len(tool.TagSlugs) != 0 {
		t.Errorf("tags should be non-nil empty: %#v / %#v", tool.Tags, tool.TagSlugs)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 不存在 / 下线 / 已软删（SQL 无行）→ ErrToolNotFound。
func TestGetToolDetailBySlugNotFound(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := testToolDetailSelect + testToolDetailFrom +
		"tools.slug = ? AND tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL LIMIT 1"
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs("offline-tool").
		WillReturnRows(sqlmock.NewRows(testToolDetailColumns))

	tool, err := repo.GetToolDetailBySlug("offline-tool")
	if !errors.Is(err, ErrToolNotFound) {
		t.Fatalf("err = %v, want ErrToolNotFound", err)
	}
	if tool != nil {
		t.Errorf("tool = %+v, want nil", tool)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// 详情主查询（id）：同 slug 的在线过滤与列；不存在（含已删的 id=20）→ ErrToolNotFound。
func TestGetToolDetailByID(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := testToolDetailSelect + testToolDetailFrom +
		"tools.id = ? AND tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL LIMIT 1"
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(3)).
		WillReturnRows(sqlmock.NewRows(testToolDetailColumns).
			AddRow(toolDetailRow(3, "notion-ai", "写作\t办公", "writing\toffice")...))

	tool, err := repo.GetToolDetailByID(3)
	if err != nil {
		t.Fatalf("GetToolDetailByID: %v", err)
	}
	if tool.ID != 3 || !tool.IsOnline || len(tool.TagSlugs) != 2 || tool.TagSlugs[1] != "office" {
		t.Errorf("unexpected tool: %+v", tool)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}

	t.Run("id=20 已删 -> ErrToolNotFound", func(t *testing.T) {
		repo2, mock2 := newToolRepoMock(t)
		mock2.ExpectQuery(regexp.QuoteMeta(expected)).
			WithArgs(uint(20)).
			WillReturnRows(sqlmock.NewRows(testToolDetailColumns))
		if _, err := repo2.GetToolDetailByID(20); !errors.Is(err, ErrToolNotFound) {
			t.Fatalf("err = %v, want ErrToolNotFound", err)
		}
		if err := mock2.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
}

// related_professions：全量职业（p.status=1），按 sort_order ASC, ptr.id ASC。
func TestGetToolRelatedProfessions(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := "SELECT p.id, p.name, p.slug, p.risk_level, p.risk_score, ptr.scene_label, ptr.reason " +
		"FROM profession_tool_relation ptr JOIN professions p ON p.id = ptr.profession_id " +
		"WHERE ptr.tool_id = ? AND p.status = 1 " +
		"ORDER BY ptr.sort_order ASC, ptr.id ASC"
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "risk_level", "risk_score", "scene_label", "reason"}).
			AddRow(1, "设计师", "designer", "high", 75, "设计出图", "r1").
			AddRow(2, "程序员", "programmer", "medium", 55, "日常编码", "r2").
			AddRow(3, "运营专员", "operator", "high", 70, "活动文案", "r3").
			AddRow(4, "产品经理", "pm", "medium", 60, "需求文档", "r4"))

	got, err := repo.GetToolRelatedProfessions(1)
	if err != nil {
		t.Fatalf("GetToolRelatedProfessions: %v", err)
	}
	if len(got) != 4 {
		t.Fatalf("len = %d, want 4（全量，不截 3）", len(got))
	}
	if got[0].ID != 1 || got[0].Name != "设计师" || got[0].Slug != "designer" || got[0].RiskLevel != "high" ||
		got[0].RiskScore != 75 || got[0].SceneLabel != "设计出图" || got[0].Reason != "r1" {
		t.Errorf("first = %+v", got[0])
	}
	if got[3].ID != 4 || got[3].Name != "产品经理" {
		t.Errorf("last = %+v", got[3])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}

	// 空结果非 nil
	repo2, mock2 := newToolRepoMock(t)
	mock2.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(99)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "risk_level", "risk_score", "scene_label", "reason"}))
	empty, err := repo2.GetToolRelatedProfessions(99)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("empty = %#v, err=%v", empty, err)
	}
	if err := mock2.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// related_articles：article_tool_relation JOIN articles(status=1) LEFT JOIN sources，published_at DESC, id DESC LIMIT 5。
func TestGetToolRelatedArticles(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := "SELECT a.id, a.title, COALESCE(s.name, '') AS source_name, a.published_at " +
		"FROM article_tool_relation r JOIN articles a ON a.id = r.article_id AND a.status = 1 " +
		"LEFT JOIN sources s ON s.id = a.source_id " +
		"WHERE r.tool_id = ? " +
		"ORDER BY a.published_at DESC, a.id DESC LIMIT ?"
	p1 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	p2 := time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(1), 5).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "source_name", "published_at"}).
			AddRow(30519, "OpenAI 发布新模型", "机器之心", p1).
			AddRow(30520, "Claude 更新", "", p2))

	got, err := repo.GetToolRelatedArticles(1)
	if err != nil {
		t.Fatalf("GetToolRelatedArticles: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].ID != 30519 || got[0].Title != "OpenAI 发布新模型" || got[0].SourceName != "机器之心" || !got[0].PublishedAt.Equal(p1) {
		t.Errorf("article[0] = %+v", got[0])
	}
	if got[1].SourceName != "" || !got[1].PublishedAt.Equal(p2) {
		t.Errorf("article[1] = %+v", got[1])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// related_paths + related_chapters：1 条 SQL 同时取回、按 chapter_id 拆分；
// 章节 pc 不存在/未发布（LEFT JOIN 为 NULL）丢弃；路径按 sort_order,path_id 排序；章节按 path_id,sort_order 排序。
func TestGetToolRelatedPathsAndChapters(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := "SELECT pt.chapter_id, pt.id, pt.note, pt.sort_order, " +
		"lp.id AS path_id, lp.title AS path_title, lp.slug AS path_slug, " +
		"pc.id AS chapter_row_id, pc.title AS chapter_title, pc.order_index AS chapter_order_index " +
		"FROM path_tool_relation pt " +
		"JOIN learning_paths lp ON lp.id = pt.path_id AND lp.status = 1 " +
		"LEFT JOIN path_chapters pc ON pc.id = pt.chapter_id AND pc.status = 1 " +
		"WHERE pt.tool_id = ? " +
		"ORDER BY pt.sort_order ASC, pt.path_id ASC, pt.chapter_id ASC, pt.id ASC"
	cols := []string{"chapter_id", "id", "note", "sort_order", "path_id", "path_title", "path_slug", "chapter_row_id", "chapter_title", "chapter_order_index"}
	// 故意乱序喂入，验证 Go 侧排序。
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows(cols).
			// 章节：path 5（sort 1）、path 2（sort 2）、path 2（sort 1）
			AddRow(42, 21, "章节推荐", 1, 5, "AI 绘画与视觉设计", "ai-art", 42, "第 4 章", 4).
			AddRow(31, 22, "章节B", 2, 2, "提示词工程进阶", "prompt-advanced", 31, "第 3 章", 3).
			AddRow(30, 23, "章节A", 1, 2, "提示词工程进阶", "prompt-advanced", 30, "第 2 章", 2).
			// 章节行但 pc 不存在/未发布（pc.id 为 NULL）→ 丢弃
			AddRow(77, 24, "未发布章节", 1, 2, "提示词工程进阶", "prompt-advanced", nil, nil, nil).
			// 路径级（chapter_id=0）：sort 3 path 1；sort 1 path 6
			AddRow(0, 25, "路径级B", 3, 1, "零基础入门 AI", "ai-basics", nil, nil, nil).
			AddRow(0, 26, "路径级A", 1, 6, "数据分析与 AI", "data-analysis", nil, nil, nil))

	paths, chapters, err := repo.GetToolRelatedPathsAndChapters(1)
	if err != nil {
		t.Fatalf("GetToolRelatedPathsAndChapters: %v", err)
	}
	if len(paths) != 2 {
		t.Fatalf("paths len = %d, want 2: %+v", len(paths), paths)
	}
	if paths[0].ID != 6 || paths[0].Title != "数据分析与 AI" || paths[0].Slug != "data-analysis" || paths[0].Note != "路径级A" {
		t.Errorf("paths[0] = %+v", paths[0])
	}
	if paths[1].ID != 1 || paths[1].Slug != "ai-basics" || paths[1].Note != "路径级B" {
		t.Errorf("paths[1] = %+v", paths[1])
	}
	if len(chapters) != 3 {
		t.Fatalf("chapters len = %d, want 3（pc 未发布的行丢弃）: %+v", len(chapters), chapters)
	}
	// path_id ASC → path 2 的两章在前（sort 1 再 sort 2），path 5 在后
	if chapters[0].ID != 30 || chapters[0].PathID != 2 || chapters[0].PathTitle != "提示词工程进阶" ||
		chapters[0].Title != "第 2 章" || chapters[0].OrderIndex != 2 || chapters[0].Note != "章节A" {
		t.Errorf("chapters[0] = %+v", chapters[0])
	}
	if chapters[1].ID != 31 || chapters[1].OrderIndex != 3 {
		t.Errorf("chapters[1] = %+v", chapters[1])
	}
	if chapters[2].ID != 42 || chapters[2].PathID != 5 || chapters[2].PathTitle != "AI 绘画与视觉设计" || chapters[2].Title != "第 4 章" || chapters[2].OrderIndex != 4 {
		t.Errorf("chapters[2] = %+v", chapters[2])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}

	// 无数据 → 两个切片都非 nil
	repo2, mock2 := newToolRepoMock(t)
	mock2.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(99)).
		WillReturnRows(sqlmock.NewRows(cols))
	p2, c2, err := repo2.GetToolRelatedPathsAndChapters(99)
	if err != nil || p2 == nil || c2 == nil || len(p2) != 0 || len(c2) != 0 {
		t.Errorf("empty = %#v / %#v, err=%v", p2, c2, err)
	}
	if err := mock2.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// related_tools：只读 tool_relations，关联工具需在线（status=1 AND is_online=1 AND deleted_at IS NULL）；无同分类回退。
func TestGetToolRelatedTools(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := "SELECT rt.id, rt.name, rt.slug, COALESCE(rt.icon, '') AS icon, COALESCE(rt.description, '') AS description, " +
		"COALESCE(rt.pricing_model, '') AS pricing_model, r.relation_type, r.note " +
		"FROM tool_relations r JOIN tools rt ON rt.id = r.related_tool_id AND rt.status = 1 AND rt.is_online = 1 AND rt.deleted_at IS NULL " +
		"WHERE r.tool_id = ? " +
		"ORDER BY r.sort_order ASC, rt.id ASC"
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "pricing_model", "relation_type", "note"}).
			AddRow(2, "Claude", "claude", "🧠", "Anthropic 的模型", "freemium", "alternative", "同类对话模型").
			AddRow(3, "Notion AI", "notion-ai", "", "", "paid", "complement", "笔记与写作搭配"))

	got, err := repo.GetToolRelatedTools(1)
	if err != nil {
		t.Fatalf("GetToolRelatedTools: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].ID != 2 || got[0].Name != "Claude" || got[0].Slug != "claude" || got[0].Icon != "🧠" ||
		got[0].PricingModel != "freemium" || got[0].RelationType != "alternative" || got[0].Note != "同类对话模型" {
		t.Errorf("tool[0] = %+v", got[0])
	}
	if got[1].Icon != "" || got[1].Description != "" || got[1].RelationType != "complement" {
		t.Errorf("tool[1] = %+v", got[1])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}

	// 无关系 → 非 nil 空切片（空态；不回退同分类）
	repo2, mock2 := newToolRepoMock(t)
	mock2.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(99)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "pricing_model", "relation_type", "note"}))
	empty, err := repo2.GetToolRelatedTools(99)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("empty = %#v, err=%v", empty, err)
	}
	if err := mock2.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

// is_favorited：SELECT 1 FROM favorites WHERE user_id=? AND type='tool' AND target_id=? LIMIT 1；
// 有行 true / 无行 false / 匿名不查库。
func TestIsToolFavorited(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := "SELECT 1 FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id = ? LIMIT 1"
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs("user-1", "7").
		WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))
	fav, err := repo.IsToolFavorited("user-1", 7)
	if err != nil || !fav {
		t.Errorf("fav = %v, err=%v, want true", fav, err)
	}

	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs("user-1", "8").
		WillReturnRows(sqlmock.NewRows([]string{"1"}))
	fav, err = repo.IsToolFavorited("user-1", 8)
	if err != nil || fav {
		t.Errorf("fav = %v, err=%v, want false", fav, err)
	}

	anon, err := repo.IsToolFavorited("", 7)
	if err != nil || anon {
		t.Errorf("anonymous fav = %v, err=%v", anon, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err) // 匿名不应触发查询
	}
}

// extras 并发：匿名 4 条查询（无 favorites）、登录 5 条；各自填充对应字段。
func TestGetToolDetailExtrasAnonymousAndLoggedIn(t *testing.T) {
	const (
		profSQL = "SELECT p.id, p.name, p.slug, p.risk_level, p.risk_score, ptr.scene_label, ptr.reason " +
			"FROM profession_tool_relation ptr JOIN professions p ON p.id = ptr.profession_id " +
			"WHERE ptr.tool_id = ? AND p.status = 1 ORDER BY ptr.sort_order ASC, ptr.id ASC"
		artSQL = "SELECT a.id, a.title, COALESCE(s.name, '') AS source_name, a.published_at " +
			"FROM article_tool_relation r JOIN articles a ON a.id = r.article_id AND a.status = 1 " +
			"LEFT JOIN sources s ON s.id = a.source_id WHERE r.tool_id = ? " +
			"ORDER BY a.published_at DESC, a.id DESC LIMIT ?"
		pathSQL = "SELECT pt.chapter_id, pt.id, pt.note, pt.sort_order, " +
			"lp.id AS path_id, lp.title AS path_title, lp.slug AS path_slug, " +
			"pc.id AS chapter_row_id, pc.title AS chapter_title, pc.order_index AS chapter_order_index " +
			"FROM path_tool_relation pt JOIN learning_paths lp ON lp.id = pt.path_id AND lp.status = 1 " +
			"LEFT JOIN path_chapters pc ON pc.id = pt.chapter_id AND pc.status = 1 " +
			"WHERE pt.tool_id = ? ORDER BY pt.sort_order ASC, pt.path_id ASC, pt.chapter_id ASC, pt.id ASC"
		toolsSQL = "SELECT rt.id, rt.name, rt.slug, COALESCE(rt.icon, '') AS icon, COALESCE(rt.description, '') AS description, " +
			"COALESCE(rt.pricing_model, '') AS pricing_model, r.relation_type, r.note " +
			"FROM tool_relations r JOIN tools rt ON rt.id = r.related_tool_id AND rt.status = 1 AND rt.is_online = 1 AND rt.deleted_at IS NULL " +
			"WHERE r.tool_id = ? ORDER BY r.sort_order ASC, rt.id ASC"
		favSQL = "SELECT 1 FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id = ? LIMIT 1"
	)

	expectFour := func(mock sqlmock.Sqlmock) {
		mock.ExpectQuery(regexp.QuoteMeta(profSQL)).WithArgs(uint(1)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "risk_level", "risk_score", "scene_label", "reason"}).
				AddRow(1, "设计师", "designer", "high", 75, "设计出图", "r1"))
		mock.ExpectQuery(regexp.QuoteMeta(artSQL)).WithArgs(uint(1), 5).
			WillReturnRows(sqlmock.NewRows([]string{"id", "title", "source_name", "published_at"}).
				AddRow(30519, "标题", "机器之心", time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)))
		mock.ExpectQuery(regexp.QuoteMeta(pathSQL)).WithArgs(uint(1)).
			WillReturnRows(sqlmock.NewRows([]string{"chapter_id", "id", "note", "sort_order", "path_id", "path_title", "path_slug", "chapter_row_id", "chapter_title", "chapter_order_index"}).
				AddRow(0, 10, "路径级", 1, 1, "零基础入门 AI", "ai-basics", nil, nil, nil).
				AddRow(4, 11, "章节级", 2, 1, "零基础入门 AI", "ai-basics", 4, "第 1 章", 1))
		mock.ExpectQuery(regexp.QuoteMeta(toolsSQL)).WithArgs(uint(1)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "pricing_model", "relation_type", "note"}).
				AddRow(2, "Claude", "claude", "🧠", "desc", "freemium", "alternative", "note"))
	}

	t.Run("匿名 4 条查询", func(t *testing.T) {
		repo, mock := newUnorderedToolRepoMock(t)
		expectFour(mock)
		extras := repo.GetToolDetailExtras(1, "")
		if len(extras.RelatedProfessions) != 1 || len(extras.RelatedArticles) != 1 ||
			len(extras.RelatedPaths) != 1 || len(extras.RelatedChapters) != 1 || len(extras.RelatedTools) != 1 {
			t.Errorf("extras = %+v", extras)
		}
		if extras.IsFavorited != nil {
			t.Errorf("anonymous IsFavorited should be nil")
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})

	t.Run("登录 5 条查询（+favorites）", func(t *testing.T) {
		repo, mock := newUnorderedToolRepoMock(t)
		expectFour(mock)
		mock.ExpectQuery(regexp.QuoteMeta(favSQL)).WithArgs("user-1", "1").
			WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))
		extras := repo.GetToolDetailExtras(1, "user-1")
		if extras.IsFavorited == nil || !*extras.IsFavorited {
			t.Errorf("IsFavorited = %v, want true", extras.IsFavorited)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
}

// 单区块失败只降级该块为 []，其它区块正常、不返回错误；favorites 失败降级为 false（键仍存在）。
func TestGetToolDetailExtrasDegradesOnBlockError(t *testing.T) {
	repo, mock := newUnorderedToolRepoMock(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT p.id, p.name, p.slug, p.risk_level, p.risk_score, ptr.scene_label, ptr.reason " +
		"FROM profession_tool_relation ptr JOIN professions p ON p.id = ptr.profession_id " +
		"WHERE ptr.tool_id = ? AND p.status = 1 ORDER BY ptr.sort_order ASC, ptr.id ASC")).
		WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "risk_level", "risk_score", "scene_label", "reason"}).
			AddRow(1, "设计师", "designer", "high", 75, "设计出图", "r1"))
	// related_articles 查询失败 → 仅该块降级为 []
	mock.ExpectQuery(regexp.QuoteMeta("SELECT a.id, a.title, COALESCE(s.name, '') AS source_name, a.published_at "+
		"FROM article_tool_relation r JOIN articles a ON a.id = r.article_id AND a.status = 1 "+
		"LEFT JOIN sources s ON s.id = a.source_id WHERE r.tool_id = ? "+
		"ORDER BY a.published_at DESC, a.id DESC LIMIT ?")).
		WithArgs(uint(1), 5).
		WillReturnError(errors.New("connection lost"))
	// paths 同样失败 → paths/chapters 一起降级
	mock.ExpectQuery(regexp.QuoteMeta("SELECT pt.chapter_id, pt.id, pt.note, pt.sort_order, " +
		"lp.id AS path_id, lp.title AS path_title, lp.slug AS path_slug, " +
		"pc.id AS chapter_row_id, pc.title AS chapter_title, pc.order_index AS chapter_order_index " +
		"FROM path_tool_relation pt JOIN learning_paths lp ON lp.id = pt.path_id AND lp.status = 1 " +
		"LEFT JOIN path_chapters pc ON pc.id = pt.chapter_id AND pc.status = 1 " +
		"WHERE pt.tool_id = ? ORDER BY pt.sort_order ASC, pt.path_id ASC, pt.chapter_id ASC, pt.id ASC")).
		WithArgs(uint(1)).
		WillReturnError(errors.New("timeout"))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT rt.id, rt.name, rt.slug, COALESCE(rt.icon, '') AS icon, COALESCE(rt.description, '') AS description, " +
		"COALESCE(rt.pricing_model, '') AS pricing_model, r.relation_type, r.note " +
		"FROM tool_relations r JOIN tools rt ON rt.id = r.related_tool_id AND rt.status = 1 AND rt.is_online = 1 AND rt.deleted_at IS NULL " +
		"WHERE r.tool_id = ? ORDER BY r.sort_order ASC, rt.id ASC")).
		WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "pricing_model", "relation_type", "note"}).
			AddRow(2, "Claude", "claude", "🧠", "desc", "freemium", "alternative", "note"))
	// favorites 失败 → false（非 nil）
	mock.ExpectQuery(regexp.QuoteMeta("SELECT 1 FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id = ? LIMIT 1")).
		WithArgs("user-1", "1").
		WillReturnError(errors.New("db down"))

	extras := repo.GetToolDetailExtras(1, "user-1")
	if len(extras.RelatedProfessions) != 1 {
		t.Errorf("related_professions should survive: %+v", extras.RelatedProfessions)
	}
	if len(extras.RelatedTools) != 1 {
		t.Errorf("related_tools should survive: %+v", extras.RelatedTools)
	}
	if extras.RelatedArticles == nil || len(extras.RelatedArticles) != 0 {
		t.Errorf("related_articles should degrade to non-nil []: %#v", extras.RelatedArticles)
	}
	if extras.RelatedPaths == nil || len(extras.RelatedPaths) != 0 || extras.RelatedChapters == nil || len(extras.RelatedChapters) != 0 {
		t.Errorf("paths/chapters should degrade to non-nil []: %#v / %#v", extras.RelatedPaths, extras.RelatedChapters)
	}
	if extras.IsFavorited == nil || *extras.IsFavorited {
		t.Errorf("favorites failure should degrade to false pointer: %v", extras.IsFavorited)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

var _ = sql.ErrNoRows
