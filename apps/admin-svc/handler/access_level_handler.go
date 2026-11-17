package handler

import (
	"fmt"
	"net/http"

	"hot-ai-backend/internal/access"
	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// 允许设置 access_level 的表
var allowedAccessLevelTables = map[string]bool{
	"articles":       true,
	"professions":    true,
	"tools":          true,
	"learning_paths": true,
	"path_chapters":  true,
}

// AdminAccessLevelHandler 通用访问级别管理
type AdminAccessLevelHandler struct{}

// NewAdminAccessLevelHandler 创建处理器
func NewAdminAccessLevelHandler() *AdminAccessLevelHandler {
	return &AdminAccessLevelHandler{}
}

// SetAccessLevelRequest 通用请求体
type SetAccessLevelRequest struct {
	// 类型: articles / professions / tools / learning_paths / path_chapters
	ContentType string `json:"content_type"`
	// 内容 ID
	ID string `json:"id"`
	// 0=游客 1=登录 2=会员
	AccessLevel int `json:"access_level"`
}

// SetAccessLevel 设置内容的访问级别
func (h *AdminAccessLevelHandler) SetAccessLevel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req SetAccessLevelRequest
	if err := httpx.Parse(r, &req); err != nil {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("参数解析失败: %w", err))
		return
	}

	if req.ContentType == "" || req.ID == "" {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("content_type 和 id 必填"))
		return
	}
	if !allowedAccessLevelTables[req.ContentType] {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("不支持的内容类型: %s", req.ContentType))
		return
	}
	if req.AccessLevel < 0 || req.AccessLevel > 2 {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("access_level 必须在 0-2 之间"))
		return
	}

	res := database.GetDB().Exec(
		fmt.Sprintf("UPDATE %s SET access_level = ? WHERE id = ?", req.ContentType),
		req.AccessLevel, req.ID,
	)
	if res.Error != nil {
		httpx.ErrorCtx(ctx, w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("未找到 %s id=%s", req.ContentType, req.ID))
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"message":      "访问级别已更新",
		"success":      true,
		"content_type": req.ContentType,
		"id":           req.ID,
		"access_level": req.AccessLevel,
		"level_name":   access.LevelName(req.AccessLevel),
		"rows":         res.RowsAffected,
	}))
}

// GetAccessLevel 查询某条内容的访问级别
func (h *AdminAccessLevelHandler) GetAccessLevel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	contentType := r.URL.Query().Get("content_type")
	id := r.URL.Query().Get("id")

	if !allowedAccessLevelTables[contentType] {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("不支持的内容类型: %s", contentType))
		return
	}
	if id == "" {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("id 必填"))
		return
	}

	var level int
	row := database.GetDB().Raw(
		fmt.Sprintf("SELECT access_level FROM %s WHERE id = ? LIMIT 1", contentType),
		id,
	).Row()
	if err := row.Scan(&level); err != nil {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("未找到记录: %w", err))
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"content_type": contentType,
		"id":           id,
		"access_level": level,
		"level_name":   access.LevelName(level),
	}))
}
