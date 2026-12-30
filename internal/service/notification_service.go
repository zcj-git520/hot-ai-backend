package service

import (
	"context"
	"time"

	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
)

// NotificationService 站内通知服务。
type NotificationService struct {
	notifRepo *repository.NotificationRepository
}

// NewNotificationService 创建站内通知服务实例
func NewNotificationService(notifRepo *repository.NotificationRepository) *NotificationService {
	return &NotificationService{notifRepo: notifRepo}
}

// NotificationItem 通知条目（响应结构）
type NotificationItem struct {
	// ID 通知 ID
	ID uint64 `json:"id"`
	// Type 通知类型：article/review/comment/template
	Type string `json:"type"`
	// Title 标题
	Title string `json:"title"`
	// Content 内容摘要
	Content string `json:"content,omitempty"`
	// ActionURL 跳转链接
	ActionURL string `json:"action_url,omitempty"`
	// ActionTargetID 关联对象 ID
	ActionTargetID *uint64 `json:"action_target_id,omitempty"`
	// ActionTargetType 关联对象类型
	ActionTargetType string `json:"action_target_type,omitempty"`
	// IsRead 是否已读
	IsRead bool `json:"is_read"`
	// ReadAt 阅读时间
	ReadAt *string `json:"read_at,omitempty"`
	// CreatedAt 创建时间
	CreatedAt string `json:"created_at"`
}

// NotificationListResponse 通知列表响应
type NotificationListResponse struct {
	// Total 总条数
	Total int64 `json:"total"`
	// Page 当前页
	Page int64 `json:"page"`
	// PageSize 每页条数
	PageSize int64 `json:"page_size"`
	// Items 通知列表
	Items []NotificationItem `json:"items"`
}

// UnreadCountResponse 未读数响应
type UnreadCountResponse struct {
	// Count 未读通知数
	Count int64 `json:"count"`
}

// MarkReadResponse 标记已读响应
type MarkReadResponse struct {
	// Success 是否成功
	Success bool `json:"success"`
}

// MarkAllReadResponse 全部标记已读响应
type MarkAllReadResponse struct {
	// Updated 更新的条数
	Updated int64 `json:"updated"`
}

// GetNotificationList 分页查询当前用户的通知
func (s *NotificationService) GetNotificationList(
	ctx context.Context,
	userID string,
	page, pageSize int,
	unreadOnly bool,
) (*NotificationListResponse, error) {
	notifications, total, err := s.notifRepo.List(ctx, userID, page, pageSize, unreadOnly)
	if err != nil {
		return nil, err
	}

	items := make([]NotificationItem, 0, len(notifications))
	for i := range notifications {
		items = append(items, toNotificationItem(&notifications[i]))
	}

	return &NotificationListResponse{
		Total:    total,
		Page:     int64(page),
		PageSize: int64(pageSize),
		Items:    items,
	}, nil
}

// GetUnreadCount 取当前用户的未读通知数
func (s *NotificationService) GetUnreadCount(ctx context.Context, userID string) (*UnreadCountResponse, error) {
	count, err := s.notifRepo.UnreadCount(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &UnreadCountResponse{Count: count}, nil
}

// MarkNotificationRead 把某条通知标记为已读。
//
// 不存在或不属于该用户 → 返回 ok=false（handler 据此回 404）。
func (s *NotificationService) MarkNotificationRead(ctx context.Context, userID string, id uint64) (bool, error) {
	return s.notifRepo.MarkRead(ctx, userID, id)
}

// MarkAllNotificationsRead 把当前用户的全部通知标记为已读
func (s *NotificationService) MarkAllNotificationsRead(ctx context.Context, userID string) (int64, error) {
	return s.notifRepo.MarkAllRead(ctx, userID)
}

// toNotificationItem 把仓储模型转成响应结构
func toNotificationItem(n *models.Notification) NotificationItem {
	item := NotificationItem{
		ID:               uint64(n.ID),
		Type:             n.Type,
		Title:            n.Title,
		Content:          n.Content,
		ActionURL:        n.ActionURL,
		ActionTargetID:   n.ActionTargetID,
		ActionTargetType: n.ActionTargetType,
		IsRead:           n.IsRead,
		CreatedAt:        n.CreatedAt.Format(time.RFC3339),
	}
	if n.ReadAt != nil {
		readAt := n.ReadAt.Format(time.RFC3339)
		item.ReadAt = &readAt
	}
	return item
}
