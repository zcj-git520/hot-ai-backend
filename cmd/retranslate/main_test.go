package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hot-ai-backend/internal/models"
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

// TestLoadPendingArticlesSQLPath 引擎认中文时走 SQL 过滤，
// 且 Go 侧再过一遍：正文已有中文的文章不补译。
func TestLoadPendingArticlesSQLPath(t *testing.T) {
	db, mock := newMockDB(t)

	// 探针：引擎认多字节字符类
	mock.ExpectQuery(regexp.QuoteMeta("SELECT '中文' REGEXP '[一-龥]'")).
		WillReturnRows(sqlmock.NewRows([]string{"matched"}).AddRow(1))

	// 主查询：SQL 里带了 NOT REGEXP 过滤
	mock.ExpectQuery("SELECT .* FROM .articles. WHERE .*NOT REGEXP.*").
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary", "content"}).
			AddRow(1, "english title", "english summary", "english body").
			AddRow(2, "already chinese", "中文摘要", "中文正文"))

	articles, err := loadPendingArticles(db, 0)
	if err != nil {
		t.Fatalf("loadPendingArticles 失败: %v", err)
	}
	if len(articles) != 1 {
		t.Fatalf("待补译文章数 = %d, 期望 1（正文已有中文的应被过滤掉）", len(articles))
	}
	if articles[0].ID != 1 {
		t.Errorf("待补译文章 ID = %d, 期望 1", articles[0].ID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestLoadPendingArticlesFallback 引擎不认中文时退回 Go 侧逐条判断。
func TestLoadPendingArticlesFallback(t *testing.T) {
	db, mock := newMockDB(t)

	// 探针：引擎不认（返回 0）
	mock.ExpectQuery(regexp.QuoteMeta("SELECT '中文' REGEXP '[一-龥]'")).
		WillReturnRows(sqlmock.NewRows([]string{"matched"}).AddRow(0))

	// 兜底扫描：按 id 分页拉回 Go 侧判断
	mock.ExpectQuery("SELECT .* FROM .articles. WHERE id > .*").
		WithArgs(uint(0)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary", "content"}).
			AddRow(7, "english title", "english summary", "english body").
			AddRow(8, "already chinese", "中文摘要", "中文正文"))
	// 第二页：空
	mock.ExpectQuery("SELECT .* FROM .articles. WHERE id > .*").
		WithArgs(uint(8)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary", "content"}))

	articles, err := loadPendingArticles(db, 0)
	if err != nil {
		t.Fatalf("loadPendingArticles 失败: %v", err)
	}
	if len(articles) != 1 {
		t.Fatalf("待补译文章数 = %d, 期望 1", len(articles))
	}
	if articles[0].ID != 7 {
		t.Errorf("待补译文章 ID = %d, 期望 7", articles[0].ID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestLoadPendingArticlesSkipsBlocked 已被供应商拒答的文章不再捞出来重试。
//
// blocked = 供应商内容安全拒答，重译也是同样的结果，只会白烧模型调用。
func TestLoadPendingArticlesSkipsBlocked(t *testing.T) {
	db, mock := newMockDB(t)

	// 探针：引擎认多字节字符类
	mock.ExpectQuery(regexp.QuoteMeta("SELECT '中文' REGEXP '[一-龥]'")).
		WillReturnRows(sqlmock.NewRows([]string{"matched"}).AddRow(1))

	// 主查询：SQL 里除了 NOT REGEXP 还要排除 blocked
	mock.ExpectQuery("SELECT .* FROM .articles. WHERE .*NOT REGEXP.*blocked.*").
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "summary", "content", "translation_status"}).
			AddRow(1, "english title", "english summary", "english body", "blocked").
			AddRow(2, "english title 2", "english summary 2", "english body 2", "unknown"))

	articles, err := loadPendingArticles(db, 0)
	if err != nil {
		t.Fatalf("loadPendingArticles 失败: %v", err)
	}
	if len(articles) != 1 {
		t.Fatalf("待补译文章数 = %d, 期望 1（blocked 的应被过滤掉）", len(articles))
	}
	if articles[0].ID != 2 {
		t.Errorf("待补译文章 ID = %d, 期望 2", articles[0].ID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("sqlmock 期望未满足: %v", err)
	}
}

// TestBuildUpdates 只写确实译好了的字段，没译好的保持原文。
func TestBuildUpdates(t *testing.T) {
	a := models.Article{
		ID:      1,
		Title:   "译好的标题",
		Summary: "译好的摘要",
		Content: "译好的正文",
	}

	tests := []struct {
		name      string
		summaryOK bool
		contentOK bool
		wantKeys  []string
		notKeys   []string
	}{
		{
			name:      "三段都译好",
			summaryOK: true,
			contentOK: true,
			wantKeys:  []string{"translation_status", "summary", "content"},
			notKeys:   []string{"title"},
		},
		{
			name:      "正文没译好",
			summaryOK: true,
			contentOK: false,
			wantKeys:  []string{"translation_status", "summary"},
			notKeys:   []string{"content", "title"},
		},
		{
			name:      "都没译好",
			summaryOK: false,
			contentOK: false,
			wantKeys:  []string{"translation_status"},
			notKeys:   []string{"summary", "content", "title"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updates := buildUpdates(a, tt.summaryOK, tt.contentOK, "partial")
			for _, k := range tt.wantKeys {
				if _, ok := updates[k]; !ok {
					t.Errorf("updates 缺字段 %q", k)
				}
			}
			for _, k := range tt.notKeys {
				if _, ok := updates[k]; ok {
					t.Errorf("updates 不该有字段 %q", k)
				}
			}
		})
	}
}

// TestBuildUpdatesSkipsEmpty 译文是空串时不写，免得把原文抹掉。
func TestBuildUpdatesSkipsEmpty(t *testing.T) {
	a := models.Article{ID: 1, Summary: "", Content: ""}
	updates := buildUpdates(a, true, true, "partial")

	if _, ok := updates["summary"]; ok {
		t.Error("summary 是空串，不该写进 updates")
	}
	if _, ok := updates["content"]; ok {
		t.Error("content 是空串，不该写进 updates")
	}
}

// TestBuildUpdatesSkipsNonChineseContent 供应商原样回显英文时不能把回显内容写回正文。
//
// 调用成功 ≠ 译文可用：回显的英文不是译文，写回去等于用回显内容覆盖原文。
func TestBuildUpdatesSkipsNonChineseContent(t *testing.T) {
	a := models.Article{ID: 1, Summary: "english summary", Content: "english body"}
	updates := buildUpdates(a, true, true, "blocked")

	if _, ok := updates["content"]; ok {
		t.Error("非中文的正文不该写进 updates（会把英文原文覆盖成回显内容）")
	}
	if got := updates["translation_status"]; got != "blocked" {
		t.Errorf("translation_status = %v, 期望 blocked", got)
	}
}

// TestTruncateTitle 标题按字符数截断（varchar(200) 按字符算，不是字节）。
func TestTruncateTitle(t *testing.T) {
	short := "短标题"
	if got := truncateTitle(short); got != short {
		t.Errorf("truncateTitle(%q) = %q, 期望原样返回", short, got)
	}

	long := strings.Repeat("中", 250)
	got := truncateTitle(long)
	if n := len([]rune(got)); n != titleMaxLen {
		t.Errorf("截断后长度 = %d, 期望 %d", n, titleMaxLen)
	}
}
