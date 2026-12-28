package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
	"gorm.io/gorm"
)

// ensureToolExistsForReview 审核/退回前校验工具存在且未软删（事务内调用）。
func ensureToolExistsForReview(tx *gorm.DB, id uint) error {
	var ids []uint
	if err := tx.Table("tools").Where("id = ? AND deleted_at IS NULL", id).Limit(1).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return types.NewNotFoundError(toolNotFoundMessage)
	}
	return nil
}

// AdminToolReviewHandler 管理后台工具审核处理器
type AdminToolReviewHandler struct {
	reviewRepo *repository.ToolReviewRepository
}

// NewAdminToolReviewHandler 创建工具审核处理器实例
func NewAdminToolReviewHandler() *AdminToolReviewHandler {
	return &AdminToolReviewHandler{
		reviewRepo: repository.NewToolReviewRepository(),
	}
}

// ApproveTool 审核通过（更新状态 + 写审核记录，同一事务）
func (h *AdminToolReviewHandler) ApproveTool(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	id, err := parsePathUint(r, "id")
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	adminID := adminActor(r)

	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := ensureToolExistsForReview(tx, id); err != nil {
			return err
		}
		if err := tx.Table("tools").Where("id = ?", id).Update("review_status", "approved").Error; err != nil {
			return err
		}
		record := &models.ToolReviewRecord{
			ToolID:  id,
			AdminID: adminID,
			Action:  "approve",
			Reason:  "",
		}
		return tx.Create(record).Error
	})
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"success": true,
		"message": "审核通过",
	}))
}

// RejectTool 审核拒绝（UPDATE tools + INSERT 审核记录，同一事务；失败整体回滚）
func (h *AdminToolReviewHandler) RejectTool(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	id, err := parsePathUint(r, "id")
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	var req struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.ErrorCtx(ctx, w, types.NewBadRequestError("invalid request body"))
		return
	}

	if strings.TrimSpace(req.Reason) == "" {
		httpx.ErrorCtx(ctx, w, types.NewBadRequestError("reason is required"))
		return
	}

	adminID := adminActor(r)

	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := ensureToolExistsForReview(tx, id); err != nil {
			return err
		}
		if err := tx.Table("tools").Where("id = ?", id).Updates(map[string]interface{}{
			"review_status":   "rejected",
			"revision_reason": req.Reason,
		}).Error; err != nil {
			return err
		}
		record := &models.ToolReviewRecord{
			ToolID:  id,
			AdminID: adminID,
			Action:  "reject",
			Reason:  req.Reason,
		}
		return tx.Create(record).Error
	})
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"success": true,
		"message": "已拒绝",
	}))
}

// RequestRevision 退回修改（UPDATE tools + INSERT 审核记录，同一事务；失败整体回滚）
func (h *AdminToolReviewHandler) RequestRevision(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	id, err := parsePathUint(r, "id")
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	var req struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.ErrorCtx(ctx, w, types.NewBadRequestError("invalid request body"))
		return
	}

	if strings.TrimSpace(req.Reason) == "" {
		httpx.ErrorCtx(ctx, w, types.NewBadRequestError("reason is required"))
		return
	}

	adminID := adminActor(r)

	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := ensureToolExistsForReview(tx, id); err != nil {
			return err
		}
		if err := tx.Table("tools").Where("id = ?", id).Updates(map[string]interface{}{
			"review_status":   "revision_requested",
			"revision_reason": req.Reason,
		}).Error; err != nil {
			return err
		}
		record := &models.ToolReviewRecord{
			ToolID:  id,
			AdminID: adminID,
			Action:  "request_revision",
			Reason:  req.Reason,
		}
		return tx.Create(record).Error
	})
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"success": true,
		"message": "已退回修改",
	}))
}

// SetToolOnline 上线工具
func (h *AdminToolReviewHandler) SetToolOnline(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	idStr := getPathValue(r, "id")
	if idStr == "" {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("缺少工具ID"))
		return
	}

	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("无效的工具ID"))
		return
	}

	result := database.GetDB().Table("tools").Where("id = ?", id).Updates(map[string]interface{}{
		"is_online": true,
	})
	if result.Error != nil {
		httpx.ErrorCtx(ctx, w, result.Error)
		return
	}
	if result.RowsAffected == 0 {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("工具不存在"))
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"success": true,
		"message": "工具已上线",
	}))
}

// SetToolOffline 下线工具
func (h *AdminToolReviewHandler) SetToolOffline(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	idStr := getPathValue(r, "id")
	if idStr == "" {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("缺少工具ID"))
		return
	}

	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("无效的工具ID"))
		return
	}

	result := database.GetDB().Table("tools").Where("id = ?", id).Updates(map[string]interface{}{
		"is_online": false,
	})
	if result.Error != nil {
		httpx.ErrorCtx(ctx, w, result.Error)
		return
	}
	if result.RowsAffected == 0 {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("工具不存在"))
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"success": true,
		"message": "工具已下线",
	}))
}
