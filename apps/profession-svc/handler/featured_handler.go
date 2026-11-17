package handler

import (
	"net/http"

	"hot-ai-backend/internal/access"
	"hot-ai-backend/internal/middleware"
	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// ProfessionFeaturedHandler 速览处理器
type ProfessionFeaturedHandler struct {
	professionService *service.ProfessionService
}

// NewProfessionFeaturedHandler 创建速览处理器实例
func NewProfessionFeaturedHandler(professionService *service.ProfessionService) *ProfessionFeaturedHandler {
	return &ProfessionFeaturedHandler{professionService: professionService}
}

// GetFeatured 速览首页用：全量职业（精简视图）
func (h *ProfessionFeaturedHandler) GetFeatured(w http.ResponseWriter, r *http.Request) {
	items, err := h.professionService.GetFeaturedAll()
	if err != nil {
		httpx.ErrorCtx(r.Context(), w, err)
		return
	}

	userLevel := middleware.GetUserLevelFromContext(r.Context())
	views := make([]service.ProfessionFeaturedView, 0, len(items))
	for i := range items {
		v := service.ToProfessionFeaturedView(&items[i], userLevel)
		views = append(views, *v)
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(views))
}

// 抑制 unused import（access 仍被 service 内部用，此处显式引用避免 go build 警告）
var _ = access.LevelName
