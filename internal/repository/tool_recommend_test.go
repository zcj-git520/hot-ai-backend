package repository

import (
	"database/sql/driver"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

const testRecommendListSelect = testToolsListSelect + ", ptr.scene_label, ptr.reason, ptr.sort_order"

const testRecommendListFrom = " FROM profession_tool_relation ptr " +
	"JOIN tools ON tools.id = ptr.tool_id AND tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL " +
	"LEFT JOIN tool_categories tc ON tc.id = tools.category_id " +
	"WHERE ptr.profession_id = ? " +
	"ORDER BY ptr.sort_order ASC, tools.id ASC"

var testRecommendListColumns = append(append([]string{}, testToolListColumns...), "scene_label", "reason", "sort_order")

func recommendToolRow(id int, slug, scene, reason string, sortOrder int) []driver.Value {
	row := toolListRow(id, slug, `["海报","艺术创作"]`, `["MJ","Midjourney"]`)
	return append(row, scene, reason, sortOrder)
}

// FindProfession：纯整数走 (id=? OR slug=? OR name=?)；非整数只按 slug/name；status=1；无行 → (nil, nil)。
func TestFindProfession(t *testing.T) {
	t.Run("by id（纯整数）", func(t *testing.T) {
		repo, mock := newToolRepoMock(t)
		expected := "SELECT id, name, slug, risk_level, risk_score FROM professions " +
			"WHERE status = 1 AND (id = ? OR slug = ? OR name = ?) LIMIT 1"
		mock.ExpectQuery(regexp.QuoteMeta(expected)).
			WithArgs(uint64(1), "1", "1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "risk_level", "risk_score"}).
				AddRow(1, "设计师", "designer", "high", 75))

		got, err := repo.FindProfession("1")
		if err != nil {
			t.Fatalf("FindProfession: %v", err)
		}
		if got == nil || got.ID != 1 || got.Name != "设计师" || got.Slug != "designer" || got.RiskLevel != "high" || got.RiskScore != 75 {
			t.Errorf("got = %+v", got)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})

	for _, kw := range []string{"designer", "设计师"} {
		t.Run("by slug/name: "+kw, func(t *testing.T) {
			repo, mock := newToolRepoMock(t)
			expected := "SELECT id, name, slug, risk_level, risk_score FROM professions " +
				"WHERE status = 1 AND (slug = ? OR name = ?) LIMIT 1"
			mock.ExpectQuery(regexp.QuoteMeta(expected)).
				WithArgs(kw, kw).
				WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "risk_level", "risk_score"}).
					AddRow(1, "设计师", "designer", "high", 75))

			got, err := repo.FindProfession(kw)
			if err != nil || got == nil || got.ID != 1 {
				t.Fatalf("got = %+v, err = %v", got, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}

	t.Run("未匹配 → (nil, nil)", func(t *testing.T) {
		repo, mock := newToolRepoMock(t)
		expected := "SELECT id, name, slug, risk_level, risk_score FROM professions " +
			"WHERE status = 1 AND (slug = ? OR name = ?) LIMIT 1"
		mock.ExpectQuery(regexp.QuoteMeta(expected)).
			WithArgs("unknown", "unknown").
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "risk_level", "risk_score"}))

		got, err := repo.FindProfession("unknown")
		if err != nil || got != nil {
			t.Errorf("got = %+v, err = %v, want (nil, nil)", got, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})

	t.Run("空白参数不查库", func(t *testing.T) {
		repo, mock := newToolRepoMock(t)
		got, err := repo.FindProfession("   ")
		if err != nil || got != nil {
			t.Errorf("got = %+v, err = %v, want (nil, nil)", got, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
}

// GetUserPrimaryProfession：读 users.preferences JSON 的 primary_profession；无行/NULL/无键/非法 JSON → ""。
func TestGetUserPrimaryProfession(t *testing.T) {
	const expected = "SELECT preferences FROM users WHERE id = ? LIMIT 1"

	cases := []struct {
		name string
		row  interface{}
		want string
	}{
		{"normal", `{"primary_profession":"设计师","theme":"dark"}`, "设计师"},
		{"trimmed", `{"primary_profession":"  设计师 "}`, "设计师"},
		{"no key", `{"theme":"dark"}`, ""},
		{"sql NULL", nil, ""},
		{"empty object", `{}`, ""},
		{"invalid json", `not-json`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock := newToolRepoMock(t)
			rows := sqlmock.NewRows([]string{"preferences"}).AddRow(tc.row)
			mock.ExpectQuery(regexp.QuoteMeta(expected)).WithArgs("user-1").WillReturnRows(rows)

			got, err := repo.GetUserPrimaryProfession("user-1")
			if err != nil {
				t.Fatalf("GetUserPrimaryProfession: %v", err)
			}
			if got != tc.want {
				t.Errorf("got = %q, want %q", got, tc.want)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}

	t.Run("no rows → 空串", func(t *testing.T) {
		repo, mock := newToolRepoMock(t)
		mock.ExpectQuery(regexp.QuoteMeta(expected)).WithArgs("ghost").
			WillReturnRows(sqlmock.NewRows([]string{"preferences"}))
		got, err := repo.GetUserPrimaryProfession("ghost")
		if err != nil || got != "" {
			t.Errorf("got = %q, err = %v", got, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})

	t.Run("空 userID 不查库", func(t *testing.T) {
		repo, mock := newToolRepoMock(t)
		got, err := repo.GetUserPrimaryProfession("")
		if err != nil || got != "" {
			t.Errorf("got = %q, err = %v", got, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
}

// GetProfessionRecommendedTools：在线过滤 + LEFT JOIN 分类 + 排序 ptr.sort_order ASC, tools.id ASC；
// 扫描 scene_label/reason/sort_order 与 29 列；tags/tag_slugs 先为非 nil 空（由 service 批量补齐）；空结果非 nil。
func TestGetProfessionRecommendedTools(t *testing.T) {
	repo, mock := newToolRepoMock(t)
	expected := testRecommendListSelect + testRecommendListFrom
	mock.ExpectQuery(regexp.QuoteMeta(expected)).
		WithArgs(uint(1)).
		WillReturnRows(sqlmock.NewRows(testRecommendListColumns).
			AddRow(recommendToolRow(7, "midjourney", "设计出图", "设计师转型必备", 1)...).
			AddRow(recommendToolRow(12, "chatgpt", "文案写作", "通用大模型", 2)...))

	got, err := repo.GetProfessionRecommendedTools(1)
	if err != nil {
		t.Fatalf("GetProfessionRecommendedTools: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	item := got[0]
	if item.ID != 7 || item.Name != "Name-midjourney" || item.Slug != "midjourney" || item.Icon != "🤖" || item.Description != "desc" {
		t.Errorf("item[0] basic = %+v", item)
	}
	if item.CategoryID != 1 || item.CategoryName != "写作类" || item.Difficulty != "beginner" || item.PricingModel != "freemium" {
		t.Errorf("item[0] category/pricing = %+v", item)
	}
	if len(item.UseCases) != 2 || item.UseCases[0] != "海报" || len(item.Aliases) != 2 || item.Aliases[0] != "MJ" {
		t.Errorf("item[0] use_cases/aliases = %v / %v", item.UseCases, item.Aliases)
	}
	if item.Rating != 0 || item.ReviewCount != 0 || item.ViewCount != 0 || item.HotRank != 19 || !item.Featured || !item.IsOnline {
		t.Errorf("item[0] metrics = %+v", item)
	}
	if item.SceneLabel != "设计出图" || item.Reason != "设计师转型必备" || item.SortOrder != 1 {
		t.Errorf("item[0] relation fields = scene=%q reason=%q sort=%d", item.SceneLabel, item.Reason, item.SortOrder)
	}
	if item.Tags == nil || len(item.Tags) != 0 || item.TagSlugs == nil || len(item.TagSlugs) != 0 {
		t.Errorf("item[0] tags should be non-nil empty before service fill: %#v / %#v", item.Tags, item.TagSlugs)
	}
	if item.IsFavorited != nil {
		t.Errorf("item[0] IsFavorited should be nil from repo")
	}
	if got[1].ID != 12 || got[1].SceneLabel != "文案写作" || got[1].Reason != "通用大模型" || got[1].SortOrder != 2 {
		t.Errorf("item[1] = %+v", got[1])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}

	t.Run("空结果返回非 nil 空切片", func(t *testing.T) {
		repo2, mock2 := newToolRepoMock(t)
		mock2.ExpectQuery(regexp.QuoteMeta(expected)).
			WithArgs(uint(99)).
			WillReturnRows(sqlmock.NewRows(testRecommendListColumns))
		empty, err := repo2.GetProfessionRecommendedTools(99)
		if err != nil || empty == nil || len(empty) != 0 {
			t.Errorf("empty = %#v, err = %v", empty, err)
		}
		if err := mock2.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
}
