package handler

import (
	"net/http"
	"strconv"

	"hot-ai-backend/apps/auth-sec/middleware"
	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// NotificationHandler 站内通知处理器。
type NotificationHandler struct {
	notificationService *service.NotificationService
}

// NewNotificationHandler 创建站内通知处理器实例
func NewNotificationHandler(notificationService *service.NotificationService) *NotificationHandler {
	return &NotificationHandler{notificationService: notificationService}
}

// GetNotifications 获取通知列表
//
// Query: page（默认 1）、page_size（默认 20）、unread_only（可选）
// 返回：{total, page, page_size, items[]}
func (h *NotificationHandler) GetNotifications(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	page, err := types.ParseQueryPositiveInt64(r, "page", 1)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}
	pageSize, err := types.ParseQueryPositiveInt64(r, "page_size", 20)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}
	unreadOnly := false
	if raw := r.URL.Query().Get("unread_only"); raw != "" {
		parsed, perr := strconv.ParseBool(raw)
		if perr != nil {
			httpx.ErrorCtx(r.Context(), w, types.NewInvalidParamError("unread_only"))
			return
		}
		unreadOnly = parsed
	}

	resp, err := h.notificationService.GetNotificationList(r.Context(), userID, int(page), int(pageSize), unreadOnly)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(resp))
}

// GetUnreadCount 获取未读通知数
func (h *NotificationHandler) GetUnreadCount(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	resp, err := h.notificationService.GetUnreadCount(r.Context(), userID)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(resp))
}

// MarkNotificationRead 标记单条通知为已读
func (h *NotificationHandler) MarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	// go-zero 的路径参数在 request context 里（pathvar.Vars），不是 r.PathValue
	raw := getPathValue(r, "id")
	if raw == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewBadRequestError("missing notification id"))
		return
	}
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, types.NewInvalidParamError("id"))
		return
	}

	ok, err := h.notificationService.MarkNotificationRead(r.Context(), userID, id)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}
	if !ok {
		// 通知不存在或不属于该用户 —— 统一 404，不泄露「这条存在但不是你的」
		httpx.ErrorCtx(r.Context(), w, types.NewNotFoundError("notification not found"))
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(service.MarkReadResponse{Success: true}))
}

// MarkAllNotificationsRead 标记全部通知为已读
func (h *NotificationHandler) MarkAllNotificationsRead(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	updated, err := h.notificationService.MarkAllNotificationsRead(r.Context(), userID)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(service.MarkAllReadResponse{Updated: updated}))
}
