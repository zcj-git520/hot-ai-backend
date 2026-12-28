package repository

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// expectProfessionFillQueries 职业列表填充关联数据时的 3 条查询（category_id=0 不发分类查询）。
func expectProfessionFillQueries(mock sqlmock.Sqlmock) {
	mock.ExpectQuery("SELECT \\* FROM `profession_impact_analysis` WHERE profession_id = \\?").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	// GetTransitionAdvice 显式列列（不读旧 JSON 列 recommended_tools）
	mock.ExpectQuery("SELECT id, profession_id, transition_paths, recommended_skills, recommended_paths, related_articles, advice_summary, created_at, updated_at FROM `profession_transition_advice` WHERE profession_id = \\?").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT \\* FROM `profession_market_data` WHERE profession_id = \\?").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
}

func professionRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "name", "slug", "status", "risk_score", "category_id"}).
		AddRow(1, "设计师", "designer", 1, 75, 0)
}

// TestSearchByKeywordFulltextFailsFallsBackToLike 复现线上 400：
// professions 没有 FULLTEXT 索引，MATCH ... AGAINST 报 1191。
// 修复后 FULLTEXT 探测失败不得污染后续 LIKE 降级查询（Count 与 Find 都要能跑）。
func TestSearchByKeywordFulltextFailsFallsBackToLike(t *testing.T) {
	mock := useMockDB(t)
	keyword := "设计师"
	likeArg := "%" + keyword + "%"

	// 1) FULLTEXT 探测：1191 无 FULLTEXT 索引
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `professions` WHERE professions.status = ? AND MATCH(name, description) AGAINST(? IN BOOLEAN MODE)")).
		WithArgs(1, keyword).
		WillReturnError(errors.New("Error 1191 (HY000): Can't find FULLTEXT index matching the column list"))

	// 2) 降级 LIKE：count（不能残留 MATCH 子句）
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `professions` WHERE professions.status = ? AND (professions.name LIKE ? OR professions.description LIKE ?)")).
		WithArgs(1, likeArg, likeArg).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	// 3) 降级 LIKE：分页查询
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `professions` WHERE professions.status = ? AND (professions.name LIKE ? OR professions.description LIKE ?) ORDER BY professions.risk_score DESC LIMIT 12")).
		WithArgs(1, likeArg, likeArg).
		WillReturnRows(professionRows())

	expectProfessionFillQueries(mock)

	repo := NewProfessionRepository()
	list, total, err := repo.SearchByKeyword(keyword, 1, 12)
	if err != nil {
		t.Fatalf("SearchByKeyword 失败（FULLTEXT 失败应降级 LIKE 成功）: %v", err)
	}
	if total != 1 || len(list) != 1 {
		t.Fatalf("total=%d len=%d, 期望 1/1", total, len(list))
	}
	if list[0].Name != "设计师" {
		t.Errorf("返回职业 = %q, 期望 设计师", list[0].Name)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestSearchByKeywordFulltextHitUsesFulltext FULLTEXT 可用且有命中时，探测之后的
// Count / Find 都走 FULLTEXT（不降级）。
func TestSearchByKeywordFulltextHitUsesFulltext(t *testing.T) {
	mock := useMockDB(t)
	keyword := "设计师"

	fulltextCount := "SELECT count(*) FROM `professions` WHERE professions.status = ? AND MATCH(name, description) AGAINST(? IN BOOLEAN MODE)"
	mock.ExpectQuery(regexp.QuoteMeta(fulltextCount)).
		WithArgs(1, keyword).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(fulltextCount)).
		WithArgs(1, keyword).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `professions` WHERE professions.status = ? AND MATCH(name, description) AGAINST(? IN BOOLEAN MODE) ORDER BY professions.risk_score DESC LIMIT 12")).
		WithArgs(1, keyword).
		WillReturnRows(professionRows())

	expectProfessionFillQueries(mock)

	repo := NewProfessionRepository()
	list, total, err := repo.SearchByKeyword(keyword, 1, 12)
	if err != nil {
		t.Fatalf("SearchByKeyword 失败: %v", err)
	}
	if total != 1 || len(list) != 1 {
		t.Fatalf("total=%d len=%d, 期望 1/1", total, len(list))
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestSearchByKeywordEmptyKeywordFallsBackToList 空白关键词走 GetList（不过滤）。
// 注意：HTTP 层 handler（apps/profession-svc/handler/profession_handler.go）在
// q 为空时直接报错「缺少搜索关键词」，本函数自身保持原行为（返回全量列表）。
func TestSearchByKeywordEmptyKeywordFallsBackToList(t *testing.T) {
	mock := useMockDB(t)

	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `professions` WHERE professions.status = ?")).
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `professions` WHERE professions.status = ? ORDER BY professions.sort_order ASC, professions.risk_score DESC LIMIT 12")).
		WithArgs(1).
		WillReturnRows(professionRows())

	expectProfessionFillQueries(mock)

	repo := NewProfessionRepository()
	list, total, err := repo.SearchByKeyword("   ", 1, 12)
	if err != nil {
		t.Fatalf("SearchByKeyword 失败: %v", err)
	}
	if total != 1 || len(list) != 1 {
		t.Fatalf("total=%d len=%d, 期望 1/1", total, len(list))
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}
