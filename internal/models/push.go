package models

import (
	"strconv"
	"time"
)

// 推送渠道。
const (
	// PushChannelNewContent 新文章推送（本期唯一启用的渠道）
	PushChannelNewContent = "new_content"
	// PushChannelWeeklyDigest 每周汇总（保留，但已停用 —— 每日汇总覆盖了它）
	PushChannelWeeklyDigest = "weekly_digest"
	// PushChannelDailyDigest 每日汇总（当前唯一的邮件通道）
	//
	// 口径：「每天最多一封，内容为前一天的文章」。
	// 幂等键是 email_deliveries 的 uk_delivery(user_id, channel, period)，
	// period 存内容日的日期字符串（如 2026-12-29）。
	PushChannelDailyDigest = "daily_digest"
)

// 退订范围。
const (
	// UnsubscribeScopeAll 退订全部邮件
	UnsubscribeScopeAll = "all"
	// UnsubscribeScopeNewContent 退订新文章推送
	UnsubscribeScopeNewContent = "new_content"
	// UnsubscribeScopeWeeklyDigest 退订周报（保留，周报已停用）
	UnsubscribeScopeWeeklyDigest = "weekly_digest"
	// UnsubscribeScopeDailyDigest 退订每日汇总邮件
	UnsubscribeScopeDailyDigest = "daily_digest"
	// UnsubscribeScopeSystemUpdate 退订系统更新通知
	UnsubscribeScopeSystemUpdate = "system_update"
)

// 投递状态。
const (
	DeliveryStatusPending = "pending"
	DeliveryStatusSent    = "sent"
	DeliveryStatusFailed  = "failed"
	DeliveryStatusSkipped = "skipped"
)

// outbox 事件状态。
const (
	PublishEventStatusPending    = "pending"
	PublishEventStatusProcessing = "processing"
	PublishEventStatusDone       = "done"
	PublishEventStatusFailed     = "failed"
)

// EmailDelivery 邮件投递记录（表 email_deliveries）。
//
// 一行 = 「某个用户在某个时间窗内的一封邮件」。
// 唯一键 uk_delivery(user_id, channel, period) 就是「每小时最多 1 封」的落地点：
// 发信前先抢这一行，抢不到就说明本时间窗已发过。
type EmailDelivery struct {
	ID           uint       `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	UserID       string     `gorm:"column:user_id;type:varchar(36);not null" json:"user_id"`
	Channel      string     `gorm:"column:channel;type:varchar(20);not null" json:"channel"`
	Period       string     `gorm:"column:period;type:varchar(20);not null" json:"period"`
	Status       string     `gorm:"column:status;type:varchar(16);not null;default:pending" json:"status"`
	ArticleCount int        `gorm:"column:article_count;not null;default:0" json:"article_count"`
	ErrorMsg     string     `gorm:"column:error_msg;type:varchar(500)" json:"error_msg,omitempty"`
	SentAt       *time.Time `gorm:"column:sent_at" json:"sent_at,omitempty"`
	CreatedAt    time.Time  `gorm:"column:created_at;autoCreateTime" json:"created_at"`
	UpdatedAt    time.Time  `gorm:"column:updated_at;autoUpdateTime" json:"updated_at"`
}

// TableName 指定表名
func (EmailDelivery) TableName() string {
	return "email_deliveries"
}

// ArticleDigestItem 投递条目明细（表 article_digest_items）。
//
// 一行 = 「某篇文章待发给/已发给某个用户」。
// 唯一键 uk_user_article(user_id, article_id) 保证「同一篇文章对同一用户只推一次」。
// DeliveryID 为 NULL 表示「已入队待发」；非 NULL 表示已归属某一封邮件。
type ArticleDigestItem struct {
	ID         uint      `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	DeliveryID *uint     `gorm:"column:delivery_id" json:"delivery_id,omitempty"`
	ArticleID  int64     `gorm:"column:article_id;not null" json:"article_id"`
	UserID     string    `gorm:"column:user_id;type:varchar(36);not null" json:"user_id"`
	Rank       int       `gorm:"column:rank;not null;default:0" json:"rank"`
	CreatedAt  time.Time `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

// TableName 指定表名
func (ArticleDigestItem) TableName() string {
	return "article_digest_items"
}

// EmailUnsubscribe 退订记录（表 email_unsubscribes）。
//
// 与 users.preferences.email_notifications 的区别：
// preferences 存「订阅意愿」，本表存「已经退订」这个事实（含时间戳与来源，可审计）。
// 发送前以本表为准。
type EmailUnsubscribe struct {
	ID        uint      `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	UserID    string    `gorm:"column:user_id;type:varchar(36);not null" json:"user_id"`
	Email     string    `gorm:"column:email;type:varchar(100);not null" json:"email"`
	Scope     string    `gorm:"column:scope;type:varchar(32);not null" json:"scope"`
	TokenHash string    `gorm:"column:token_hash;type:char(64)" json:"token_hash,omitempty"`
	Source    string    `gorm:"column:source;type:varchar(32);not null;default:link" json:"source"`
	CreatedAt time.Time `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

// TableName 指定表名
func (EmailUnsubscribe) TableName() string {
	return "email_unsubscribes"
}

// ArticlePublishEvent 文章发布事件 outbox（表 article_publish_events）。
//
// 采集器在「插入文章的同一个事务」里追加一行；推送 worker 轮询 status='pending'
// 的行做投递。这样发信失败绝不影响文章入库，采集器重启也不丢事件。
type ArticlePublishEvent struct {
	ID          uint       `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	ArticleID   int64      `gorm:"column:article_id;not null" json:"article_id"`
	EventType   string     `gorm:"column:event_type;type:varchar(20);not null;default:new_content" json:"event_type"`
	Status      string     `gorm:"column:status;type:varchar(16);not null;default:pending" json:"status"`
	Attempts    int        `gorm:"column:attempts;not null;default:0" json:"attempts"`
	LastError   string     `gorm:"column:last_error;type:varchar(500)" json:"last_error,omitempty"`
	CreatedAt   time.Time  `gorm:"column:created_at;autoCreateTime" json:"created_at"`
	ProcessedAt *time.Time `gorm:"column:processed_at" json:"processed_at,omitempty"`
	// UpdatedAt 领取时刻（抢到事件时刷新）——
	// worker 崩了以后要靠它把「僵死的 processing 行」复位回 pending，
	// 否则那篇文章就再也不会被推送了。
	UpdatedAt time.Time `gorm:"column:updated_at;autoUpdateTime" json:"updated_at"`
}

// TableName 指定表名
func (ArticlePublishEvent) TableName() string {
	return "article_publish_events"
}

// Notification 站内通知（表 notifications）。
//
// type 取值：article（文章推送）/ review / comment / template。
// action_target_type 取值：article / tool / profession / learningPath。
type Notification struct {
	ID               uint       `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	UserID           string     `gorm:"column:user_id;type:varchar(100);not null;index:idx_user_id" json:"user_id"`
	Type             string     `gorm:"column:type;type:varchar(50);not null" json:"type"`
	Title            string     `gorm:"column:title;type:varchar(200);not null" json:"title"`
	Content          string     `gorm:"column:content;type:text" json:"content,omitempty"`
	ActionURL        string     `gorm:"column:action_url;type:varchar(500)" json:"action_url,omitempty"`
	ActionTargetID   *uint64    `gorm:"column:action_target_id;type:bigint unsigned" json:"action_target_id,omitempty"`
	ActionTargetType string     `gorm:"column:action_target_type;type:varchar(50)" json:"action_target_type,omitempty"`
	IsRead           bool       `gorm:"column:is_read;not null;default:false" json:"is_read"`
	ReadAt           *time.Time `gorm:"column:read_at" json:"read_at,omitempty"`
	DedupeKey        *string    `gorm:"column:dedupe_key;type:varchar(191)" json:"dedupe_key,omitempty"`
	CreatedAt        time.Time  `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

// TableName 指定表名
func (Notification) TableName() string {
	return "notifications"
}

// 站内通知类型 / 关联对象类型常量。
const (
	NotificationTypeArticle = "article"

	NotificationTargetTypeArticle = "article"
)

// NotificationDedupeKey 生成站内通知的去重键。
//
// 格式：article:{article_id}:{user_id} —— 同一篇文章对同一用户只写一行通知。
// 唯一索引 uk_dedupe 建在 notifications.dedupe_key 上（见迁移 035）。
func NotificationDedupeKey(articleID int64, userID string) string {
	return "article:" + strconv.FormatInt(articleID, 10) + ":" + userID
}
