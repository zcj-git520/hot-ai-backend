package crawler

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"hot-ai-backend/internal/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newMockDB 创建一个基于 sqlmock 的测试数据库连接
func newMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()

	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}

	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		SkipDefaultTransaction: true, // 避免额外 BEGIN/COMMIT 干扰断言
		Logger:                 logger.Discard,
	})
	if err != nil {
		t.Fatalf("创建 gorm 连接失败: %v", err)
	}

	t.Cleanup(func() { _ = sqlDB.Close() })
	return db, mock
}

func TestArticleExistsByURL(t *testing.T) {
	const url = "https://www.theverge.com/ai-artificial-intelligence/1034815/california-openai-hugging-face-lawsuit"

	tests := []struct {
		name      string
		original  string
		rowExists bool
		want      bool
		wantQuery bool
	}{
		{
			name:      "已入库文章返回 true",
			original:  url,
			rowExists: true,
			want:      true,
			wantQuery: true,
		},
		{
			name:      "新文章返回 false",
			original:  url,
			rowExists: false,
			want:      false,
			wantQuery: true,
		},
		{
			name:      "空 original_url 不查库直接返回 false",
			original:  "",
			rowExists: false,
			want:      false,
			wantQuery: false,
		},
		{
			name:      "空白 original_url 不查库直接返回 false",
			original:  "   ",
			rowExists: false,
			want:      false,
			wantQuery: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMockDB(t)

			if tt.wantQuery {
				rows := sqlmock.NewRows([]string{"count(*)"}).AddRow(0)
				if tt.rowExists {
					rows = sqlmock.NewRows([]string{"count(*)"}).AddRow(1)
				}
				mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*)")).
					WithArgs(tt.original).
					WillReturnRows(rows)
			}

			got, err := articleExistsByURL(db, tt.original)
			if err != nil {
				t.Fatalf("articleExistsByURL 返回错误: %v", err)
			}
			if got != tt.want {
				t.Errorf("articleExistsByURL(%q) = %v, 期望 %v", tt.original, got, tt.want)
			}

			if err := mock.ExpectationsWereMet(); err != nil {
				t.Errorf("未满足的 SQL 期望: %v", err)
			}
		})
	}
}

// TestProcessAndStoreArticleSkipsExisting 回归测试：
// 抓取器每轮都会把同一个 URL 重新取一遍，若入库前不做幂等检查，
// 同一篇文章会被反复插入（生产环境实测同一 URL 一天被插入 21 次）。
func TestProcessAndStoreArticleSkipsExisting(t *testing.T) {
	const url = "https://www.theverge.com/tech/1035027/tech-leaders-nvidia-jensen-huang-theories"

	db, mock := newMockDB(t)

	// 期望：只做一次存在性查询，绝不执行 INSERT
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*)")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(1))

	// 已入库 → 读它的译文状态
	// （这一条原来没写预期，sqlmock 报"not expected"后被 articleTranslationStatus
	//  吞掉，测试照样绿 —— 实际走的是"需要补译"分支，等于新路径完全没被测到）
	mock.ExpectQuery(regexp.QuoteMeta("translation_status")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"translation_status"}).AddRow(TranslationStatusOK))

	article := models.Article{
		Title:       "科技领袖们坚信，黄仁勋的离职是一场针对他的阴谋",
		Content:     "正文内容",
		Summary:     "摘要",
		OriginalURL: url,
		SourceName:  "AI | THE VERGE",
	}

	if err := ProcessAndStoreArticle(context.Background(), article, db, true, nil); err != nil {
		t.Fatalf("ProcessAndStoreArticle 返回错误: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("重复文章应被跳过，不应有 INSERT；未满足的 SQL 期望: %v", err)
	}
}

// TestSourceDomainFromURL 来源域名必须取 URL 的 host，
// 不能用整条原文链接：sources.domain 只有 varchar(200)，
// 长链接会插入失败，而且每篇文章都会新建一行来源。
func TestSourceDomainFromURL(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want string
	}{
		{
			name: "取 https 的 host 并去掉 www. 前缀",
			url:  "https://www.theverge.com/ai-artificial-intelligence/1034815/california-openai-hugging-face-lawsuit",
			want: "theverge.com",
		},
		{
			name: "带端口也只取 host",
			url:  "http://localhost:8080/news/12345",
			want: "localhost:8080",
		},
		{
			name: "超长链接也只返回 host",
			url:  "https://example.com/" + strings.Repeat("a", 400),
			want: "example.com",
		},
		{
			name: "空链接返回默认值",
			url:  "",
			want: "unknown.com",
		},
		{
			name: "非法链接返回默认值",
			url:  "not-a-url",
			want: "unknown.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sourceDomainFromURL(tt.url); got != tt.want {
				t.Errorf("sourceDomainFromURL(%q) = %q, 期望 %q", tt.url, got, tt.want)
			}
		})
	}
}

// TestProcessAndStoreArticleInsertsNewArticle 新文章必须正常入库
func TestProcessAndStoreArticleInsertsNewArticle(t *testing.T) {
	const url = "https://example.com/a-brand-new-post"

	db, mock := newMockDB(t)

	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*)")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(0))

	// 正文指纹查重（同一篇文章的不同 URL 靠它挡住）
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*)")).
		WithArgs(contentFingerprint("正文内容")).
		WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(0))

	// 来源表：查不到则新建（domain 取 URL 的 host，不是整条链接）
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `sources` WHERE domain = ?")).
		WithArgs("example.com").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "domain"}))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO `sources`")).
		WillReturnResult(sqlmock.NewResult(7, 1))

	// 文章行 + 发布事件 outbox 行在同一个事务里提交
	// （发信失败绝不影响文章入库）
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO `articles`")+".*"+regexp.QuoteMeta("`content_fingerprint`")).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO `article_publish_events`")).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO `article_stats`")).
		WillReturnResult(sqlmock.NewResult(1, 1))

	article := models.Article{
		Title:       "全新文章",
		Content:     "正文内容",
		Summary:     "摘要",
		OriginalURL: url,
		SourceName:  "AI | THE VERGE",
	}

	if err := ProcessAndStoreArticle(context.Background(), article, db, true, nil); err != nil {
		t.Fatalf("ProcessAndStoreArticle 返回错误: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("未满足的 SQL 期望: %v", err)
	}
}

// TestProcessAndStoreArticleSkipsDuplicateFingerprint 正文指纹重复必须跳过入库。
//
// original_url 唯一索引只能挡住"同一个 URL 重复入库"；同一篇文章被两个源收录、
// 或带 UTM 追踪参数时，URL 不同但正文一样，靠正文指纹挡住。
func TestProcessAndStoreArticleSkipsDuplicateFingerprint(t *testing.T) {
	const url = "https://example.com/same-article?utm_source=rss"

	db, mock := newMockDB(t)

	// URL 没入过库，但正文指纹已经存在
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*)")).
		WithArgs(url).
		WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*)")).
		WithArgs(contentFingerprint("正文内容")).
		WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(1))

	article := models.Article{
		Title:       "同一篇文章",
		Content:     "正文内容",
		Summary:     "摘要",
		OriginalURL: url,
		SourceName:  "AI | THE VERGE",
	}

	if err := ProcessAndStoreArticle(context.Background(), article, db, true, nil); err != nil {
		t.Fatalf("ProcessAndStoreArticle 返回错误: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("指纹重复的文章应被跳过，不应有 INSERT；未满足的 SQL 期望: %v", err)
	}
}
