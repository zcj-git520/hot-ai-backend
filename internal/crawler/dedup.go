package crawler

import (
	"errors"
	"strings"

	"hot-ai-backend/internal/models"

	"github.com/go-sql-driver/mysql"
	"github.com/zeromicro/go-zero/core/logx"
	"gorm.io/gorm"
)

// ArticleURLUniqueKey articles 表上 original_url 的唯一索引名（见 migrations/022_dedupe_articles.sql）
const ArticleURLUniqueKey = "uk_article_original_url"

// ArticleTitleUniqueKey articles 表上 title 的唯一索引名（见 migrations/001_create_tables.sql:85）
const ArticleTitleUniqueKey = "uk_title"

// articleExistsByURL 判断该原文链接的文章是否已经入库。
//
// 背景：抓取器每轮都会重新拉取 Miniflux feed 的最新条目——已读条目同样会被再次返回
// （GetFeedEntries 的 status=unread 过滤被注释掉了），而 MarkFeedAsRead 并不能阻止重复拉取。
// 入库前若不做幂等检查，同一篇文章每轮都会被重新插入一次
// （生产环境实测：同一 URL 一天被插入 21 次，抽样 500 条中 409 条是重复的）。
func articleExistsByURL(db *gorm.DB, originalURL string) (bool, error) {
	if db == nil {
		return false, nil
	}

	originalURL = strings.TrimSpace(originalURL)
	if originalURL == "" {
		return false, nil
	}

	var count int64
	if err := db.Model(&models.Article{}).
		Where("original_url = ?", originalURL).
		Count(&count).Error; err != nil {
		return false, err
	}

	return count > 0, nil
}

// articleExistsByFingerprint 判断是否已有正文指纹相同的文章。
//
// 022 迁移加的 original_url 唯一索引只能挡住"同一个 URL 重复入库"，
// 但同一篇文章被不同源收录、或带 UTM 追踪参数时，URL 不同正文相同，
// 仍会重复入库。指纹按"去标签去空白后的正文"算，与 URL 无关。
func articleExistsByFingerprint(db *gorm.DB, fingerprint string) (bool, error) {
	if db == nil || fingerprint == "" {
		return false, nil
	}

	var count int64
	if err := db.Model(&models.Article{}).
		Where("content_fingerprint = ?", fingerprint).
		Count(&count).Error; err != nil {
		return false, err
	}

	return count > 0, nil
}

// needsRetranslation 判断已入库的文章是否需要补译。
//
// ok 说明译文完整，跳过即可（省掉一次昂贵的模型调用）。
// blocked 说明供应商拒答（内容安全过滤），再译一次也是同样的结果 ——
// 重试没用，只会白烧一次模型调用，也跳过。
// unknown / partial / failed / 空 都说明译文没译好，需要补译 ——
// 这些文章当初入库时正文翻译失败，被幂等检查挡住了，再也没机会补。
func needsRetranslation(status string) bool {
	switch status {
	case TranslationStatusOK, TranslationStatusBlocked:
		return false
	default:
		return true
	}
}

// articleTranslationStatus 读已入库文章的译文状态。
//
// 查不到或查库出错都返回空串 —— 空串在 needsRetranslation 里判为"需要补译"，
// 宁可多翻一次，也不要把欠账的译文永远漏掉。
func articleTranslationStatus(db *gorm.DB, originalURL string) string {
	if db == nil {
		return ""
	}

	originalURL = strings.TrimSpace(originalURL)
	if originalURL == "" {
		return ""
	}

	var status string
	err := db.Model(&models.Article{}).
		Where("original_url = ?", originalURL).
		Pluck("translation_status", &status).Error
	if err != nil {
		logx.Errorf("读取译文状态失败: %v", err)
		return ""
	}
	return status
}

// isDuplicateEntryError 判断是否为 MySQL 唯一键冲突（错误码 1062）
func isDuplicateEntryError(err error) bool {
	if err == nil {
		return false
	}

	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062
	}

	return strings.Contains(err.Error(), "Duplicate entry")
}

// isDuplicateURLKeyError 判断唯一键冲突是否发生在 original_url 上。
// 只有这个冲突可以当成"文章已存在"安静跳过；其它唯一键（如 uk_title）冲突是真实错误。
func isDuplicateURLKeyError(err error) bool {
	if !isDuplicateEntryError(err) {
		return false
	}
	return strings.Contains(err.Error(), ArticleURLUniqueKey)
}

// isDuplicateTitleKeyError 判断唯一键冲突是否发生在 title 上（uk_title）。
//
// 为什么单独处理（而不是当成真实错误）：
//
//	articles 表上 title 有唯一键（migrations/001_create_tables.sql:85）。
//	采集器每轮都会重新拉到「固定标题的连载文章」
//	（比如少数派每周固定的「本周看什么 | 最近值得一看的 10 部作品」），
//	第一期入库之后，后续每一期都会被这个唯一键挡掉。
//	这属于正常跳过，不是采集故障 —— 但之前它走的是
//	logx.Errorf("创建文章失败: ...") → 每天刷几千条 Error 1062，
//	看起来像采集器坏了，还把调用方的「本轮失败数」也带偏了。
//
//	所以：撞 uk_title 按信息级「跳过」记录，不当成错误。
//	注意：这里不改 uk_title 本身（改唯一键是 schema 级变更，会改变入库语义，
//	牵连去重与已有数据 —— 不该在推送上线前引入）。
func isDuplicateTitleKeyError(err error) bool {
	if !isDuplicateEntryError(err) {
		return false
	}
	return strings.Contains(err.Error(), ArticleTitleUniqueKey)
}
