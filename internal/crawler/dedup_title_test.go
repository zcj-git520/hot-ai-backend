package crawler

import (
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
)

// 撞 uk_title（文章标题唯一键）不是采集故障，是正常跳过 ——
// 采集器每轮都会重新拉到固定标题的连载文章（第一期入库之后每期都被挡掉）。
// 所以它要能被单独识别出来：按信息级跳过，而不是当成 Error 刷屏。
func TestIsDuplicateTitleKeyError(t *testing.T) {
	dup := &mysql.MySQLError{
		Number:  1062,
		Message: "Duplicate entry '本周看什么 | 最近值得一看的 10 部作品' for key 'articles.uk_title'",
	}
	if !isDuplicateTitleKeyError(dup) {
		t.Errorf("uk_title 冲突应当被识别为标题重复")
	}

	// 撞的是 original_url —— 不是标题冲突
	urlDup := &mysql.MySQLError{
		Number:  1062,
		Message: "Duplicate entry 'https://example.com/a' for key 'articles.uk_article_original_url'",
	}
	if isDuplicateTitleKeyError(urlDup) {
		t.Errorf("original_url 冲突不应当被当成标题重复")
	}
	if !isDuplicateURLKeyError(urlDup) {
		t.Errorf("original_url 冲突应当被识别为 URL 重复")
	}

	// 不是唯一键冲突（比如连接断了）—— 两种判定都应为 false
	other := errors.New("Error 2006: MySQL server has gone away")
	if isDuplicateTitleKeyError(other) || isDuplicateURLKeyError(other) {
		t.Errorf("非唯一键冲突的错误不应当被当成重复")
	}
}
