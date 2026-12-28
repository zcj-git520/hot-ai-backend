package repository

import (
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hot-ai-backend/internal/database"
)

// useMockDB 用 sqlmock 替换全局 database.DB，测试结束恢复原值。
func useMockDB(t *testing.T) sqlmock.Sqlmock {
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

	old := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = old
		_ = sqlDB.Close()
	})
	return mock
}

// TestArticleGetListSelectsStatus 文章列表 SQL 必须选 articles.status，
// 否则 models.Article.Status 恒为 0（库里全是 1）。
func TestArticleGetListSelectsStatus(t *testing.T) {
	mock := useMockDB(t)

	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `articles` WHERE articles.status = ?")).
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	// 整条 SELECT 列清单里必须包含 articles.status（含在 regexp.QuoteMeta 里，
	// 漏选就会匹配失败，sqlmock 直接返回错误）。
	selectSQL := "SELECT articles.id,articles.title,articles.summary,articles.original_url," +
		"articles.source_id,articles.category_id,articles.author,articles.published_at," +
		"articles.status,articles.created_at,articles.access_level,articles.translation_status," +
		"articles.ai_directness,articles.ai_relevance_score,articles.ai_confidence," +
		"articles.depth_level,articles.depth_score,articles.profession_impacts " +
		"FROM `articles` WHERE articles.status = ? ORDER BY articles.published_at DESC LIMIT 20"
	mock.ExpectQuery(regexp.QuoteMeta(selectSQL)).
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "title", "status", "source_id", "category_id", "published_at", "created_at",
		}).AddRow(
			101, "测试文章", 1, 5, 2,
			time.Date(2026, 12, 22, 10, 0, 0, 0, time.Local),
			time.Date(2026, 12, 22, 10, 5, 0, 0, time.Local),
		))

	// fillArticleData 的关联查询：来源 / 分类 / 标签 / 统计（都返回空，不关心内容）
	mock.ExpectQuery("SELECT \\* FROM `sources` WHERE id = \\?").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT \\* FROM `categories` WHERE id = \\?").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT \\* FROM `article_tag_relation` WHERE article_id = \\?").WillReturnRows(sqlmock.NewRows([]string{"article_id"}))
	mock.ExpectQuery("SELECT \\* FROM `article_stats` WHERE article_id = \\?").WillReturnRows(sqlmock.NewRows([]string{"id"}))

	repo := NewArticleRepository()
	articles, total, err := repo.GetList(1, 20, "", "")
	if err != nil {
		t.Fatalf("GetList 失败: %v", err)
	}
	if total != 1 {
		t.Fatalf("total = %d, 期望 1", total)
	}
	if len(articles) != 1 {
		t.Fatalf("返回文章数 = %d, 期望 1", len(articles))
	}
	if articles[0].Status != 1 {
		t.Errorf("列表文章 status = %d, 期望 1（SELECT 需包含 articles.status）", articles[0].Status)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}
