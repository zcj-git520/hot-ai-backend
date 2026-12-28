package handler

import (
	"hot-ai-backend/apps/auth-sec/middleware"
	"net/http"

	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// UserHandler 用户处理器
type UserHandler struct {
	userService     *service.UserService
	favoriteService *service.FavoriteService
}

// NewUserHandler 创建用户处理器实例
func NewUserHandler(userService *service.UserService, favoriteService *service.FavoriteService) *UserHandler {
	return &UserHandler{
		userService:     userService,
		favoriteService: favoriteService,
	}
}

// GetProfile 获取用户资料
func (h *UserHandler) GetProfile(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	resp, err := h.userService.GetUserProfile(r.Context(), userID)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(resp))
}

// UpdateProfile 更新用户资料
func (h *UserHandler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	var req service.UserProfileRequest
	if err := httpx.Parse(r, &req); err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	err := h.userService.UpdateUserProfile(r.Context(), userID, &req)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(map[string]interface{}{
		"success": true,
	}))
}

// UpdatePreferences 更新偏好设置
func (h *UserHandler) UpdatePreferences(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	var req service.UserPreferencesRequest
	if err := httpx.Parse(r, &req); err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	err := h.userService.UpdateUserPreferences(r.Context(), userID, &req)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(map[string]interface{}{
		"success": true,
	}))
}

// ChangePassword 修改密码
func (h *UserHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	var req service.ChangePasswordRequest
	if err := httpx.Parse(r, &req); err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	err := h.userService.ChangePassword(r.Context(), userID, &req)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(map[string]interface{}{
		"success": true,
	}))
}

// GetFavorites 获取收藏列表
// Query: page（默认 1）、page_size（默认 20）、type（可选）
// page / page_size 非正整数 → 400 JSON；page 超界 → 200 空 items，total 不变。
func (h *UserHandler) GetFavorites(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	// 解析查询参数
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
	favType := r.URL.Query().Get("type")
	var favTypePtr *string
	if favType != "" {
		favTypePtr = &favType
	}

	resp, err := h.favoriteService.GetFavoriteList(r.Context(), userID, page, pageSize, favTypePtr)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(resp))
}

// AddFavorite 添加收藏
// 同一用户重复收藏同一 (type, target_id) 幂等：返回 200 + 已有收藏行，不新增行。
func (h *UserHandler) AddFavorite(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	var req service.CreateFavoriteRequest
	if err := httpx.Parse(r, &req); err != nil {
		httpx.ErrorCtx(r.Context(), w, types.NewBadRequestError(err.Error()))
		return
	}

	favorite, err := h.favoriteService.CreateFavorite(r.Context(), userID, &req)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(map[string]interface{}{
		"success":  true,
		"favorite": favorite,
	}))
}

// DeleteFavorite 删除收藏
// 路径参数 :id 是 favorite 行的 id（不是 tool id）。
// 不存在 → 404 JSON；删除他人收藏 → 403 JSON；未登录（中间件）→ 401 JSON。
func (h *UserHandler) DeleteFavorite(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserIDFromContext(r.Context())
	if userID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewUnauthorizedError("unauthorized"))
		return
	}

	// go-zero 的路径参数在 request context 里（pathvar.Vars），不是 gorilla/mux
	favoriteID := getPathValue(r, "id")
	if favoriteID == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewBadRequestError("missing favorite id"))
		return
	}

	err := h.favoriteService.DeleteFavorite(r.Context(), userID, favoriteID)
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(map[string]interface{}{
		"success": true,
	}))
}
