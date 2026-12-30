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

// NotificationRepository 站内通知仓储。
type NotificationRepository struct{}

// NewNotificationRepository 创建站内通知仓储实例
func NewNotificationRepository() *NotificationRepository {
	return &NotificationRepository{}
}

// List 分页查询某个用户的通知。
//
// unreadOnly=true 时只返回未读的。
func (r *NotificationRepository) List(ctx context.Context, userID string, page, pageSize int, unreadOnly bool) ([]models.Notification, int64, error) {
	var (
		notifications []models.Notification
		total         int64
	)

	query := database.GetDB().WithContext(ctx).Model(&models.Notification{}).
		Where("user_id = ?", userID)

	if unreadOnly {
		query = query.Where("is_read = ?", false)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return notifications, 0, nil
	}

	offset := (page - 1) * pageSize
	err := query.Order("created_at DESC, id DESC").
		Offset(offset).Limit(pageSize).
		Find(&notifications).Error
	if err != nil {
		return nil, 0, err
	}
	return notifications, total, nil
}

// UnreadCount 统计某个用户的未读通知数
func (r *NotificationRepository) UnreadCount(ctx context.Context, userID string) (int64, error) {
	var n int64
	err := database.GetDB().WithContext(ctx).
		Model(&models.Notification{}).
		Where("user_id = ? AND is_read = ?", userID, false).
		Count(&n).Error
	return n, err
}

// MarkRead 把某条通知标记为已读。
//
// 只允许改自己的通知（user_id 条件）—— 改他人通知等价于 404，
// 不泄露「这条通知存在但不属于你」。
//
// 返回 false 表示「这条通知不存在或不属于该用户」。
func (r *NotificationRepository) MarkRead(ctx context.Context, userID string, id uint64) (bool, error) {
	res := database.GetDB().WithContext(ctx).
		Model(&models.Notification{}).
		Where("id = ? AND user_id = ?", id, userID).
		Updates(map[string]interface{}{
			"is_read": true,
			"read_at": time.Now(),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// MarkAllRead 把某个用户的全部通知标记为已读，返回影响的行数
func (r *NotificationRepository) MarkAllRead(ctx context.Context, userID string) (int64, error) {
	res := database.GetDB().WithContext(ctx).
		Model(&models.Notification{}).
		Where("user_id = ? AND is_read = ?", userID, false).
		Updates(map[string]interface{}{
			"is_read": true,
			"read_at": time.Now(),
		})
	return res.RowsAffected, res.Error
}

// Create 写一条通知（幂等：dedupe_key 重复时不重复写行）。
//
// 返回 created=false 表示「这条通知此前已经写过」——
// 靠 notifications.uk_dedupe 唯一约束裁决，不靠「先查后写」。
func (r *NotificationRepository) Create(ctx context.Context, n *models.Notification) (bool, error) {
	err := database.GetDB().WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(n).Error
	if err != nil {
		return false, err
	}
	return n.ID != 0, nil
}

// GetByID 取某条通知（不属于该用户时返回 nil）
func (r *NotificationRepository) GetByID(ctx context.Context, userID string, id uint64) (*models.Notification, error) {
	var n models.Notification
	err := database.GetDB().WithContext(ctx).
		Where("id = ? AND user_id = ?", id, userID).
		First(&n).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &n, nil
}
