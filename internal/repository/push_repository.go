package repository

import (
	"context"
	"errors"
	"time"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PushRepository 推送模块仓储。
//
// 幂等一律靠数据库唯一约束，不靠「先查后写」——并发下「先查后写」必然漏。
type PushRepository struct{}

// NewPushRepository 创建推送仓储实例
func NewPushRepository() *PushRepository {
	return &PushRepository{}
}

// ────────────────────────────────────────────────────────────
// outbox：文章发布事件
// ────────────────────────────────────────────────────────────

// ClaimPendingEvents 领取待处理的发布事件。
//
// 做法是「在事务里 SELECT ... FOR UPDATE 锁住若干行 → 把它们从 pending 改成
// processing → 再把改过的行读出来」。
//
// 为什么必须放在一个事务里：
//
//	「UPDATE ... LIMIT n」再「SELECT status='processing' 的前 n 行」这种两步写法
//	在并发下会串味 —— 第二个 worker 的 UPDATE 可能一条都没抢到（RowsAffected=0），
//	但它后面的 SELECT 会把**别人**抢到的 processing 行也读出来，
//	于是同一篇文章被投递两次。
//	锁行 + 在同一事务里改状态，读回来的就一定是自己刚抢到的那批。
//
// 并发 worker 抢同一批时，第二个 worker 会阻塞在行锁上；
// 第一个 worker 提交后，第二个 worker 的 SELECT FOR UPDATE 看到的是
// 「已经被改成 processing 的行」，条件 status='pending' 不再成立 → 抢不到。
func (r *PushRepository) ClaimPendingEvents(ctx context.Context, eventType string, limit int) ([]models.ArticlePublishEvent, error) {
	db := database.GetDB()

	var events []models.ArticlePublishEvent

	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if limit <= 0 {
			limit = 100
		}

		var ids []uint
		if err := tx.Model(&models.ArticlePublishEvent{}).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("status = ? AND event_type = ?", models.PublishEventStatusPending, eventType).
			Order("id ASC").
			Limit(limit).
			Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}

		// 抢到：pending → processing，attempts +1
		if err := tx.Model(&models.ArticlePublishEvent{}).
			Where("id IN ? AND status = ?", ids, models.PublishEventStatusPending).
			Updates(map[string]interface{}{
				"status":     models.PublishEventStatusProcessing,
				"attempts":   gorm.Expr("attempts + 1"),
				"last_error": "",
			}).Error; err != nil {
			return err
		}

		return tx.Where("id IN ?", ids).
			Order("id ASC").
			Find(&events).Error
	})
	if err != nil {
		return nil, err
	}
	return events, nil
}

// PendingEvents 只读地列出待处理的发布事件（不抢占、不改状态）。
//
// 给 --dry-run 用：预演时一个字节都不能改库，
// 所以不能用 ClaimPendingEvents（它会把行改成 processing）。
func (r *PushRepository) PendingEvents(ctx context.Context, eventType string, limit int) ([]models.ArticlePublishEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	var events []models.ArticlePublishEvent
	err := database.GetDB().WithContext(ctx).
		Where("status = ? AND event_type = ?", models.PublishEventStatusPending, eventType).
		Order("id ASC").
		Limit(limit).
		Find(&events).Error
	if err != nil {
		return nil, err
	}
	return events, nil
}

// MarkEventDone 标记事件处理完成
func (r *PushRepository) MarkEventDone(ctx context.Context, id uint) error {
	return database.GetDB().WithContext(ctx).
		Model(&models.ArticlePublishEvent{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":       models.PublishEventStatusDone,
			"processed_at": time.Now(),
			"last_error":   "",
		}).Error
}

// MarkEventFailed 标记事件处理失败（记录错误原因，供重试与排查）。
//
// retryable=true 时把状态退回 pending —— 下一轮 worker 会重新领取它
// （attempts 每次领取 +1，超过上限就不再重试，避免僵尸重试刷屏）。
// retryable=false 时落到 failed，视为终态。
func (r *PushRepository) MarkEventFailed(ctx context.Context, id uint, lastErr string, retryable bool) error {
	status := models.PublishEventStatusFailed
	if retryable {
		status = models.PublishEventStatusPending
	}
	return database.GetDB().WithContext(ctx).
		Model(&models.ArticlePublishEvent{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":     status,
			"last_error": truncate(lastErr, 500),
		}).Error
}

// ResetProcessingEvents 把僵死的 processing 事件退回 pending（worker 崩溃后自愈）。
//
// 「worker 抢占后进程被杀」会留下永远 processing 的行，
// 这些文章就再也不会被推送了。所以启动时按 updated_at 阈值把它们复位。
func (r *PushRepository) ResetProcessingEvents(ctx context.Context, staleBefore time.Time) (int64, error) {
	res := database.GetDB().WithContext(ctx).
		Model(&models.ArticlePublishEvent{}).
		Where("status = ? AND updated_at < ?", models.PublishEventStatusProcessing, staleBefore).
		Updates(map[string]interface{}{
			"status": models.PublishEventStatusPending,
		})
	return res.RowsAffected, res.Error
}

// ────────────────────────────────────────────────────────────
// 投递记录：email_deliveries
// ────────────────────────────────────────────────────────────

// TryCreateDelivery 尝试占用某个用户在某个时间窗的一封邮件额度。
//
// 返回 (delivery, created, err)：
//   - created=true  → 本时间窗的额度归当前调用者，可以发这封邮件
//   - created=false → 该时间窗已有一行（已发过或别人抢到了），本次不发
//
// 靠唯一键 uk_delivery(user_id, channel, period) 裁决，
// 并发下只有一方能插入成功。
func (r *PushRepository) TryCreateDelivery(ctx context.Context, userID, channel, period string) (*models.EmailDelivery, bool, error) {
	db := database.GetDB()

	delivery := &models.EmailDelivery{
		UserID:  userID,
		Channel: channel,
		Period:  period,
		Status:  models.DeliveryStatusPending,
	}

	// DoNothing：撞上唯一键就什么都不做（不覆盖已有行的状态）
	err := db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(delivery).Error
	if err != nil {
		return nil, false, err
	}

	if delivery.ID != 0 {
		// 插入成功 —— 额度归我们
		return delivery, true, nil
	}

	// 撞上唯一键 —— 读回已有行看它是不是「待发」（pending 但还没发出去）
	var existing models.EmailDelivery
	err = db.WithContext(ctx).
		Where("user_id = ? AND channel = ? AND period = ?", userID, channel, period).
		First(&existing).Error
	if err != nil {
		return nil, false, err
	}
	return &existing, false, nil
}

// DeliveryExists 只读地判断「这个用户在这个渠道这一期是否已经有投递行」。
//
// 给 --dry-run 用：预演必须零写入，所以不能用 TryCreateDelivery
// （它会插入一行额度行再删掉 —— 库里留有短暂写痕迹，
// 而且额度行要是没删掉，正式跑时唯一键命中，整期直接被跳过）。
// 这里只做一次 SELECT，不改任何行。
func (r *PushRepository) DeliveryExists(ctx context.Context, userID, channel, period string) (bool, error) {
	var count int64
	err := database.GetDB().WithContext(ctx).
		Model(&models.EmailDelivery{}).
		Where("user_id = ? AND channel = ? AND period = ?", userID, channel, period).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// MarkDeliverySent 标记投递成功
func (r *PushRepository) MarkDeliverySent(ctx context.Context, id uint, articleCount int) error {
	return database.GetDB().WithContext(ctx).
		Model(&models.EmailDelivery{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":        models.DeliveryStatusSent,
			"article_count": articleCount,
			"sent_at":       time.Now(),
			"error_msg":     "",
		}).Error
}

// MarkDeliveryFailed 标记投递失败（记错误原因；下一期不再补发）
func (r *PushRepository) MarkDeliveryFailed(ctx context.Context, id uint, articleCount int, lastErr string) error {
	return database.GetDB().WithContext(ctx).
		Model(&models.EmailDelivery{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":        models.DeliveryStatusFailed,
			"article_count": articleCount,
			"error_msg":     truncate(lastErr, 500),
		}).Error
}

// MarkDeliverySkipped 标记投递被跳过（例如用户已退订）
func (r *PushRepository) MarkDeliverySkipped(ctx context.Context, id uint) error {
	return database.GetDB().WithContext(ctx).
		Model(&models.EmailDelivery{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":    models.DeliveryStatusSkipped,
			"error_msg": "",
		}).Error
}

// ────────────────────────────────────────────────────────────
// 投递条目：article_digest_items
// ────────────────────────────────────────────────────────────

// TryAddDigestItem 尝试给用户加入一篇文章的待发条目。
//
// 返回 added=true 表示「这篇文章此前没给这个用户入过队」——
// 靠唯一键 uk_user_article(user_id, article_id) 裁决，
// 保证「同一篇文章对同一用户只推一次」。
func (r *PushRepository) TryAddDigestItem(ctx context.Context, userID string, articleID int64, rank int) (bool, error) {
	item := &models.ArticleDigestItem{
		UserID:    userID,
		ArticleID: articleID,
		Rank:      rank,
	}
	err := database.GetDB().WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(item).Error
	if err != nil {
		return false, err
	}
	return item.ID != 0, nil
}

// PendingDigestItems 取某个用户待发（delivery_id IS NULL）的条目
func (r *PushRepository) PendingDigestItems(ctx context.Context, userID string, limit int) ([]models.ArticleDigestItem, error) {
	var items []models.ArticleDigestItem
	err := database.GetDB().WithContext(ctx).
		Where("user_id = ? AND delivery_id IS NULL", userID).
		Order("rank ASC, id ASC").
		Limit(limit).
		Find(&items).Error
	return items, err
}

// AttachDigestItems 把待发条目绑定到某个投递记录（一封邮件）。
//
// 只绑定「仍然没有被别的投递记录认领」的条目（delivery_id IS NULL），
// 并返回真正被绑上的那些 —— 这样即使两个 worker 同时处理同一个用户，
// 也不会把同一篇文章发两遍。
func (r *PushRepository) AttachDigestItems(ctx context.Context, userID string, deliveryID uint, itemIDs []uint) ([]uint, error) {
	if len(itemIDs) == 0 {
		return nil, nil
	}

	res := database.GetDB().WithContext(ctx).
		Model(&models.ArticleDigestItem{}).
		Where("user_id = ? AND id IN ? AND delivery_id IS NULL", userID, itemIDs).
		Update("delivery_id", deliveryID)
	if res.Error != nil {
		return nil, res.Error
	}

	// 回查真正归属这封邮件的条目
	var attached []models.ArticleDigestItem
	err := database.GetDB().WithContext(ctx).
		Where("delivery_id = ?", deliveryID).
		Order("rank ASC, id ASC").
		Find(&attached).Error
	if err != nil {
		return nil, err
	}

	ids := make([]uint, 0, len(attached))
	for _, a := range attached {
		ids = append(ids, a.ID)
	}
	return ids, nil
}

// DeleteDelivery 删掉一条投递记录，把这个时间窗的额度还回去。
//
// 用在「抢到了额度但发现没有待发内容」的情况 ——
// 如果只是把它标成 skipped，这一行的唯一键还在，
// 这个用户这一整个小时就再也发不出邮件了（额度被白白吃掉）。
func (r *PushRepository) DeleteDelivery(ctx context.Context, id uint) error {
	return database.GetDB().WithContext(ctx).
		Where("id = ?", id).
		Delete(&models.EmailDelivery{}).Error
}

// ReleaseDigestItems 把某一封投递记录下的条目释放回待发队列（delivery_id 置 NULL）。
//
// 用在「发信失败」的场景：邮件没发出去，条目必须回到待发队列，
// 否则它们会被这封失败的投递记录「扣住」，永远发不出去（用户会漏收）。
// 释放后，下一个时间窗的补发（FlushOverflow）会把它们合并成一封重发。
func (r *PushRepository) ReleaseDigestItems(ctx context.Context, deliveryID uint) error {
	return database.GetDB().WithContext(ctx).
		Model(&models.ArticleDigestItem{}).
		Where("delivery_id = ?", deliveryID).
		Update("delivery_id", nil).Error
}

// CountFailedDeliveries 数某个用户在某个渠道上最近一段时间内的失败投递次数。
//
// 用来给重试封顶：同一个用户连续失败太多次（比如邮箱根本不存在），
// 再怎么重试也发不出去，只会刷日志 —— 超过上限就不再自动重试，
// 等用户自己改邮箱或重新订阅。
func (r *PushRepository) CountFailedDeliveries(ctx context.Context, userID, channel string, since time.Time) (int64, error) {
	var n int64
	err := database.GetDB().WithContext(ctx).
		Model(&models.EmailDelivery{}).
		Where("user_id = ? AND channel = ? AND status = ? AND updated_at >= ?",
			userID, channel, models.DeliveryStatusFailed, since).
		Count(&n).Error
	return n, err
}

// ItemsByIDs 按 ID 取某个用户的投递条目（保持传入顺序）
func (r *PushRepository) ItemsByIDs(ctx context.Context, userID string, ids []uint, out *[]models.ArticleDigestItem) error {
	if len(ids) == 0 {
		return nil
	}
	var items []models.ArticleDigestItem
	err := database.GetDB().WithContext(ctx).
		Where("user_id = ? AND id IN ?", userID, ids).
		Order("rank ASC, id ASC").
		Find(&items).Error
	if err != nil {
		return err
	}
	*out = items
	return nil
}

// UsersWithPendingItems 找出还有待发条目的用户 ID（去重）。
//
// 用于「超出每小时配额的篇目合并成一封汇总」的补发：
// 这些条目当时发不出去（额度用完了），要等下一个时间窗一起发。
func (r *PushRepository) UsersWithPendingItems(ctx context.Context, limit int) ([]string, error) {
	var userIDs []string
	err := database.GetDB().WithContext(ctx).
		Model(&models.ArticleDigestItem{}).
		Where("delivery_id IS NULL").
		Distinct().
		Order("user_id ASC").
		Limit(limit).
		Pluck("user_id", &userIDs).Error
	return userIDs, err
}

// CountPendingDigestItems 数某个用户待发条目数
func (r *PushRepository) CountPendingDigestItems(ctx context.Context, userID string) (int64, error) {
	var n int64
	err := database.GetDB().WithContext(ctx).
		Model(&models.ArticleDigestItem{}).
		Where("user_id = ? AND delivery_id IS NULL", userID).
		Count(&n).Error
	return n, err
}

// ────────────────────────────────────────────────────────────
// 退订：email_unsubscribes
// ────────────────────────────────────────────────────────────

// AddUnsubscribe 记录一条退订（幂等：同一用户同一 scope 重复写不报错）
func (r *PushRepository) AddUnsubscribe(ctx context.Context, userID, email, scope, tokenHash, source string) error {
	unsub := &models.EmailUnsubscribe{
		UserID:    userID,
		Email:     email,
		Scope:     scope,
		TokenHash: tokenHash,
		Source:    source,
	}
	return database.GetDB().WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(unsub).Error
}

// RemoveUnsubscribe 删除退订记录（重新订阅）
func (r *PushRepository) RemoveUnsubscribe(ctx context.Context, userID, scope string) error {
	return database.GetDB().WithContext(ctx).
		Where("user_id = ? AND scope = ?", userID, scope).
		Delete(&models.EmailUnsubscribe{}).Error
}

// IsUnsubscribed 判断用户是否在某个 scope 上已退订。
//
// scope=all 视为退订全部。
func (r *PushRepository) IsUnsubscribed(ctx context.Context, userID, scope string) (bool, error) {
	var n int64
	err := database.GetDB().WithContext(ctx).
		Model(&models.EmailUnsubscribe{}).
		Where("user_id = ? AND scope IN ?", userID, []string{scope, models.UnsubscribeScopeAll}).
		Count(&n).Error
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// UnsubscribeRecord 查一条退订记录（退订端点用；不存在返回 nil）
func (r *PushRepository) UnsubscribeRecord(ctx context.Context, userID, scope string) (*models.EmailUnsubscribe, error) {
	var unsub models.EmailUnsubscribe
	err := database.GetDB().WithContext(ctx).
		Where("user_id = ? AND scope = ?", userID, scope).
		First(&unsub).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &unsub, nil
}

// truncate 截断字符串到指定长度（按 rune，避免切坏 UTF-8）
func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
