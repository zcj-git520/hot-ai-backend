package main

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hot-ai-backend/internal/models"
)

// 补跑要能识别出「哪些文章缺 AI 产出」。
func TestNeedsBackfill(t *testing.T) {
	cases := []struct {
		name string
		art  models.Article
		want bool
	}{
		{"全新文章没有审核产出", models.Article{}, true},
		{"有审核产出但没有职业影响", models.Article{
			AIDirectness: "direct", DepthLevel: "surface", AIConfidence: 0.9,
		}, true},
		{"审核产出与职业影响都齐了", models.Article{
			AIDirectness: "direct", DepthLevel: "surface", AIConfidence: 0.9,
			ProfessionImpacts: models.JSONPathList{
				map[string]interface{}{"profession": "交互设计师", "relevance": 0.9},
			},
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := needsBackfill(c.art); got != c.want {
				t.Errorf("needsBackfill = %v, 期望 %v", got, c.want)
			}
		})
	}
}

// 职业影响要能落成 models.JSONPathList
func TestToProfessionImpacts(t *testing.T) {
	impacts := []models.ProfessionImpact{
		{Profession: "交互设计师", Relevance: 0.92, Reason: "视觉工作被压缩"},
	}
	got := toProfessionImpacts(impacts)
	if len(got) != 1 {
		t.Fatalf("应有 1 条, 实际 %d", len(got))
	}
	// JSONPathList 的元素类型就是 map[string]interface{}，直接取用（无需类型断言）。
	m := got[0]
	if m["profession"] != "交互设计师" {
		t.Errorf("profession 不对: %#v", m["profession"])
	}
	if m["relevance"].(float64) != 0.92 {
		t.Errorf("relevance 不对: %#v", m["relevance"])
	}
}

// ---------------------------------------------------------------------------
// T10：--mode / --tool-relations-only 与文章-工具关联兜底回填
// ---------------------------------------------------------------------------

func TestResolveMode(t *testing.T) {
	cases := []struct {
		name              string
		mode              string
		toolRelationsOnly bool
		want              string
		wantErr           bool
	}{
		{"默认 ai（旧用法不变）", "", false, modeAI, false},
		{"显式 ai", "ai", false, modeAI, false},
		{"--mode=rel-tools", "rel-tools", false, modeRelTools, false},
		{"--tool-relations-only 等价 rel-tools", "ai", true, modeRelTools, false},
		{"两者都给 rel-tools 也行", "rel-tools", true, modeRelTools, false},
		{"大小写/空白容错", "  REL-TOOLS ", false, modeRelTools, false},
		{"非法 mode 报错", "foo", false, "", true},
		{"非法 mode + tool-relations-only 也报错", "foo", true, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := resolveMode(c.mode, c.toolRelationsOnly)
			if c.wantErr {
				if err == nil {
					t.Fatalf("resolveMode(%q, %v) 应报错, 实际 %q", c.mode, c.toolRelationsOnly, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveMode(%q, %v) 返回错误: %v", c.mode, c.toolRelationsOnly, err)
			}
			if got != c.want {
				t.Errorf("resolveMode(%q, %v) = %q, 期望 %q", c.mode, c.toolRelationsOnly, got, c.want)
			}
		})
	}
}

const (
	selectOnlineToolsSQL       = "SELECT id, slug, name, aliases FROM `tools` WHERE status = ? AND is_online = ? AND deleted_at IS NULL ORDER BY id ASC"
	selectPublishedArticlesSQL = "SELECT id, title, summary FROM `articles` WHERE status = ? ORDER BY id ASC"
	insertArticleToolRelSQL    = "INSERT IGNORE INTO `article_tool_relation` (`article_id`, `tool_id`, `source`, `score`) VALUES (?, ?, 'ai', ?)"
)

func newBackfillMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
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
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db, mock
}

func expectOnlineTools(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(regexp.QuoteMeta(selectOnlineToolsSQL)).
		WithArgs(1, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "aliases"}).
			AddRow(1, "chatgpt", "ChatGPT", `["GPT","OpenAI"]`).
			AddRow(2, "midjourney", "Midjourney", `["MJ"]`))
}

// dry-run：只读工具候选 + 文章（id/title/summary），命中结果只打印、不写任何行。
func TestBackfillToolRelationsDryRun(t *testing.T) {
	db, mock := newBackfillMockDB(t)
	expectOnlineTools(mock)
	mock.ExpectQuery(regexp.QuoteMeta(selectPublishedArticlesSQL)).
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary"}).
			AddRow(10, "ChatGPT 新功能发布", "摘要").
			AddRow(11, "普通文章", "与工具无关"))

	// 若 dry-run 还尝试写库，sqlmock 会返回 unexpected call 错误 → backfillToolRelations 返回 error
	if err := backfillToolRelations(db, true, 0); err != nil {
		t.Fatalf("dry-run 不应报错: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("未满足的 SQL 期望: %v", err)
	}
}

// 兜底回填写 article_tool_relation(source='ai')：标题/摘要命中 name/别名/slug（大小写不敏感包含）。
func TestBackfillToolRelationsWritesAIToolRelations(t *testing.T) {
	db, mock := newBackfillMockDB(t)
	expectOnlineTools(mock)
	mock.ExpectQuery(regexp.QuoteMeta(selectPublishedArticlesSQL)).
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary"}).
			AddRow(10, "用 chatgpt 写代码", "摘要").
			AddRow(11, "Midjourney 与 ChatGPT 对比", "").
			AddRow(12, "普通文章", "没有命中任何工具"))

	// 文章 10：标题命中 chatgpt → 1 条
	mock.ExpectExec(regexp.QuoteMeta(insertArticleToolRelSQL)).
		WithArgs(uint(10), uint(1), 0.0).
		WillReturnResult(sqlmock.NewResult(1, 1))
	// 文章 11：标题同时命中 chatgpt(1) / midjourney(2)，按候选（tools.id）顺序写
	mock.ExpectExec(regexp.QuoteMeta(insertArticleToolRelSQL)).
		WithArgs(uint(11), uint(1), 0.0).
		WillReturnResult(sqlmock.NewResult(2, 1))
	mock.ExpectExec(regexp.QuoteMeta(insertArticleToolRelSQL)).
		WithArgs(uint(11), uint(2), 0.0).
		WillReturnResult(sqlmock.NewResult(3, 1))

	if err := backfillToolRelations(db, false, 0); err != nil {
		t.Fatalf("兜底回填返回错误: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("未满足的 SQL 期望: %v", err)
	}
}

// 幂等 + --limit：已有行（如 manual）时 INSERT IGNORE 不新增也不报错；limit 限制命中的文章数。
func TestBackfillToolRelationsIdempotentAndLimit(t *testing.T) {
	db, mock := newBackfillMockDB(t)
	expectOnlineTools(mock)
	mock.ExpectQuery(regexp.QuoteMeta(selectPublishedArticlesSQL)).
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary"}).
			AddRow(10, "ChatGPT 教程", "").
			AddRow(11, "GPT 技巧", ""))

	// 文章 10 已有行（manual 或上次 ai）→ RowsAffected=0，保持原行不动
	mock.ExpectExec(regexp.QuoteMeta(insertArticleToolRelSQL)).
		WithArgs(uint(10), uint(1), 0.0).
		WillReturnResult(sqlmock.NewResult(0, 0))

	// limit=1：命中 1 篇就停，文章 11 不再写（多写会触发 unexpected Exec → 返回错误）
	if err := backfillToolRelations(db, false, 1); err != nil {
		t.Fatalf("幂等/limit 场景不应报错: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("未满足的 SQL 期望: %v", err)
	}
}

// 写关联失败要能被调用方感知（返回 error，非零退出码）；不 panic、继续跑后面的文章。
func TestBackfillToolRelationsReportsWriteFailure(t *testing.T) {
	db, mock := newBackfillMockDB(t)
	expectOnlineTools(mock)
	mock.ExpectQuery(regexp.QuoteMeta(selectPublishedArticlesSQL)).
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary"}).
			AddRow(10, "ChatGPT 教程", "").
			AddRow(11, "Midjourney 教程", ""))

	mock.ExpectExec(regexp.QuoteMeta(insertArticleToolRelSQL)).
		WithArgs(uint(10), uint(1), 0.0).
		WillReturnError(errors.New("boom"))
	mock.ExpectExec(regexp.QuoteMeta(insertArticleToolRelSQL)).
		WithArgs(uint(11), uint(2), 0.0).
		WillReturnResult(sqlmock.NewResult(2, 1))

	if err := backfillToolRelations(db, false, 0); err == nil {
		t.Fatal("有文章写关联失败时应返回错误（便于脚本感知/重跑）")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("失败后仍应继续处理后面的文章；未满足的 SQL 期望: %v", err)
	}
}
