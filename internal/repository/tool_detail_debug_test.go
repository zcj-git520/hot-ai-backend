package repository

import (
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

// T31/T32：详情 extras 的 SQL 计数/关联耗时统计与故障注入（TOOL_SVC_FAULT_BLOCK）。

const (
	dbgProfSQL = "SELECT p.id, p.name, p.slug, p.risk_level, p.risk_score, ptr.scene_label, ptr.reason " +
		"FROM profession_tool_relation ptr JOIN professions p ON p.id = ptr.profession_id " +
		"WHERE ptr.tool_id = ? AND p.status = 1 ORDER BY ptr.sort_order ASC, ptr.id ASC"
	dbgArticleSQL = "SELECT a.id, a.title, COALESCE(s.name, '') AS source_name, a.published_at " +
		"FROM article_tool_relation r JOIN articles a ON a.id = r.article_id AND a.status = 1 " +
		"LEFT JOIN sources s ON s.id = a.source_id WHERE r.tool_id = ? " +
		"ORDER BY a.published_at DESC, a.id DESC LIMIT ?"
	dbgPathSQL = "SELECT pt.chapter_id, pt.id, pt.note, pt.sort_order, " +
		"lp.id AS path_id, lp.title AS path_title, lp.slug AS path_slug, " +
		"pc.id AS chapter_row_id, pc.title AS chapter_title, pc.order_index AS chapter_order_index " +
		"FROM path_tool_relation pt JOIN learning_paths lp ON lp.id = pt.path_id AND lp.status = 1 " +
		"LEFT JOIN path_chapters pc ON pc.id = pt.chapter_id AND pc.status = 1 " +
		"WHERE pt.tool_id = ? ORDER BY pt.sort_order ASC, pt.path_id ASC, pt.chapter_id ASC, pt.id ASC"
	dbgToolsSQL = "SELECT rt.id, rt.name, rt.slug, COALESCE(rt.icon, '') AS icon, COALESCE(rt.description, '') AS description, " +
		"COALESCE(rt.pricing_model, '') AS pricing_model, r.relation_type, r.note " +
		"FROM tool_relations r JOIN tools rt ON rt.id = r.related_tool_id AND rt.status = 1 AND rt.is_online = 1 AND rt.deleted_at IS NULL " +
		"WHERE r.tool_id = ? ORDER BY r.sort_order ASC, rt.id ASC"
	dbgFavSQL = "SELECT 1 FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id = ? LIMIT 1"
)

// expectDebugExtrasRows 注册 4 个关联查询，各返回 1~2 行（与 T6 详情测试同形状）。
func expectDebugExtrasRows(mock sqlmock.Sqlmock, toolID uint) {
	mock.ExpectQuery(regexp.QuoteMeta(dbgProfSQL)).WithArgs(toolID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "risk_level", "risk_score", "scene_label", "reason"}).
			AddRow(1, "设计师", "designer", "high", 75, "设计出图", "r1").
			AddRow(2, "程序员", "programmer", "medium", 55, "日常编码", "r2"))
	mock.ExpectQuery(regexp.QuoteMeta(dbgArticleSQL)).WithArgs(toolID, 5).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "source_name", "published_at"}).
			AddRow(30519, "标题", "机器之心", time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)))
	mock.ExpectQuery(regexp.QuoteMeta(dbgPathSQL)).WithArgs(toolID).
		WillReturnRows(sqlmock.NewRows([]string{"chapter_id", "id", "note", "sort_order", "path_id", "path_title", "path_slug", "chapter_row_id", "chapter_title", "chapter_order_index"}).
			AddRow(0, 10, "入门必备", 1, 1, "零基础入门 AI", "ai-basics", nil, nil, nil).
			AddRow(4, 11, "主用工具", 2, 1, "零基础入门 AI", "ai-basics", 4, "第 1 章", 1))
	mock.ExpectQuery(regexp.QuoteMeta(dbgToolsSQL)).WithArgs(toolID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "icon", "description", "pricing_model", "relation_type", "note"}).
			AddRow(2, "Claude", "claude", "🧠", "desc", "freemium", "alternative", "note"))
}

// T32 统计：匿名 extras 执行 4 条 SQL、登录 5 条（+favorites）；关联耗时非负且不含 favorites。
func TestGetToolDetailExtrasSQLStats(t *testing.T) {
	t.Setenv(faultBlockEnv, "")

	t.Run("匿名 4 条", func(t *testing.T) {
		repo, mock := newUnorderedToolRepoMock(t)
		expectDebugExtrasRows(mock, 1)

		extras := repo.GetToolDetailExtras(1, "")
		if extras.SQLCount != 4 {
			t.Errorf("SQLCount = %d, want 4", extras.SQLCount)
		}
		if extras.RelatedQueryTime < 0 {
			t.Errorf("RelatedQueryTime = %v, want >= 0", extras.RelatedQueryTime)
		}
		if extras.IsFavorited != nil {
			t.Errorf("anonymous IsFavorited should be nil")
		}
		if len(extras.RelatedProfessions) != 2 || len(extras.RelatedArticles) != 1 ||
			len(extras.RelatedPaths) != 1 || len(extras.RelatedChapters) != 1 || len(extras.RelatedTools) != 1 {
			t.Errorf("unexpected extras: %+v", extras)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})

	t.Run("登录 5 条（+favorites）", func(t *testing.T) {
		repo, mock := newUnorderedToolRepoMock(t)
		expectDebugExtrasRows(mock, 1)
		mock.ExpectQuery(regexp.QuoteMeta(dbgFavSQL)).WithArgs("user-1", "1").
			WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))

		extras := repo.GetToolDetailExtras(1, "user-1")
		if extras.SQLCount != 5 {
			t.Errorf("SQLCount = %d, want 5", extras.SQLCount)
		}
		if extras.RelatedQueryTime < 0 {
			t.Errorf("RelatedQueryTime = %v, want >= 0", extras.RelatedQueryTime)
		}
		if extras.IsFavorited == nil || !*extras.IsFavorited {
			t.Errorf("IsFavorited = %v, want true", extras.IsFavorited)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
}

// T31 故障注入：TOOL_SVC_FAULT_BLOCK 指定区块 → 该块 []、其它块正常；查询仍执行（SQL 条数仍 4）；
// paths/chapters 共用 1 条 SQL 但按区块分别降级；all / 逗号多选 / 大小写空白 / 未知值。
func TestGetToolDetailExtrasFaultInjection(t *testing.T) {
	cases := []struct {
		name         string
		env          string
		wantProf     int
		wantArticles int
		wantPaths    int
		wantChapters int
		wantTools    int
	}{
		{"unset", "", 2, 1, 1, 1, 1},
		{"unknown value ignored", "bogus", 2, 1, 1, 1, 1},
		{"related_professions", "related_professions", 0, 1, 1, 1, 1},
		{"related_articles", "related_articles", 2, 0, 1, 1, 1},
		{"related_paths 仅降级 paths", "related_paths", 2, 1, 0, 1, 1},
		{"related_chapters 仅降级 chapters", "related_chapters", 2, 1, 1, 0, 1},
		{"related_tools", "related_tools", 2, 1, 1, 1, 0},
		{"comma separated", "related_articles, related_tools", 2, 0, 1, 1, 0},
		{"case/space insensitive", "  RELATED_PROFESSIONS , related_chapters ", 0, 1, 1, 0, 1},
		{"all", "all", 0, 0, 0, 0, 0},
		{"mixed all", "related_tools,ALL", 0, 0, 0, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(faultBlockEnv, tc.env)
			repo, mock := newUnorderedToolRepoMock(t)
			expectDebugExtrasRows(mock, 1)

			extras := repo.GetToolDetailExtras(1, "")
			if len(extras.RelatedProfessions) != tc.wantProf ||
				len(extras.RelatedArticles) != tc.wantArticles ||
				len(extras.RelatedPaths) != tc.wantPaths ||
				len(extras.RelatedChapters) != tc.wantChapters ||
				len(extras.RelatedTools) != tc.wantTools {
				t.Errorf("lens = prof:%d articles:%d paths:%d chapters:%d tools:%d, want %d/%d/%d/%d/%d",
					len(extras.RelatedProfessions), len(extras.RelatedArticles), len(extras.RelatedPaths),
					len(extras.RelatedChapters), len(extras.RelatedTools),
					tc.wantProf, tc.wantArticles, tc.wantPaths, tc.wantChapters, tc.wantTools)
			}
			// 降级区块必须是非 nil 空切片（JSON 为 [] 而非 null）
			if extras.RelatedProfessions == nil || extras.RelatedArticles == nil || extras.RelatedPaths == nil ||
				extras.RelatedChapters == nil || extras.RelatedTools == nil {
				t.Errorf("degraded slices must be non-nil: %#v", extras)
			}
			// 故障注入不改变 SQL 条数（查询照常执行后丢弃结果）
			if extras.SQLCount != 4 {
				t.Errorf("SQLCount = %d, want 4（故障注入不改变 SQL 条数）", extras.SQLCount)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}
}

// 登录 + 故障注入：SQLCount 仍 5，favorites 不受故障开关影响。
func TestGetToolDetailExtrasFaultInjectionLoggedIn(t *testing.T) {
	t.Setenv(faultBlockEnv, "related_articles")
	repo, mock := newUnorderedToolRepoMock(t)
	expectDebugExtrasRows(mock, 1)
	mock.ExpectQuery(regexp.QuoteMeta(dbgFavSQL)).WithArgs("user-1", "1").
		WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))

	extras := repo.GetToolDetailExtras(1, "user-1")
	if len(extras.RelatedArticles) != 0 || len(extras.RelatedProfessions) != 2 || len(extras.RelatedTools) != 1 {
		t.Errorf("extras = %+v", extras)
	}
	if extras.SQLCount != 5 {
		t.Errorf("SQLCount = %d, want 5", extras.SQLCount)
	}
	if extras.IsFavorited == nil || !*extras.IsFavorited {
		t.Errorf("IsFavorited = %v, want true", extras.IsFavorited)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
}

func TestParseDetailFaults(t *testing.T) {
	cases := []struct {
		raw  string
		want detailFaults
	}{
		{"", detailFaults{}},
		{"   ", detailFaults{}},
		{"related_professions", detailFaults{professions: true}},
		{"related_articles,related_tools", detailFaults{articles: true, tools: true}},
		{"Related_Chapters", detailFaults{chapters: true}},
		{"all", detailFaults{professions: true, articles: true, paths: true, chapters: true, tools: true}},
		{"unknown,related_paths", detailFaults{paths: true}},
	}
	for _, tc := range cases {
		if got := parseDetailFaults(tc.raw); got != tc.want {
			t.Errorf("parseDetailFaults(%q) = %+v, want %+v", tc.raw, got, tc.want)
		}
	}
}
