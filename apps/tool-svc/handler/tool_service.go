package handler

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/rest/httpx"
	"hot-ai-backend/internal/middleware"
	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/types"
)

type ToolServiceHandler struct {
	svc *service.ToolService
}

func NewToolServiceHandler(svc *service.ToolService) *ToolServiceHandler {
	return &ToolServiceHandler{svc: svc}
}

// ToolCategories 工具类别列表
func (h *ToolServiceHandler) ToolCategories(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	categories, err := h.svc.CategoryList(ctx)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(categories))
}

// ToolList 工具列表
// 过滤/排序/搜索见 PRD §5.6：非法参数值 → 400 JSON {code:400,message:"invalid <param> value"}；
// 未知参数忽略；page/page_size 非法回落默认值（不 400），page_size 上限 100。
func (h *ToolServiceHandler) ToolList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := r.URL.Query()

	q := service.ToolListQuery{
		Page:     parseListPage(query.Get("page")),
		PageSize: parseListPageSize(query.Get("page_size")),
	}

	// category_id：int；非整数 → 400（合法但不存在的 7/999/0/负数 → 200 空列表，按精确匹配过滤）
	if raw := query.Get("category_id"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			httpx.ErrorCtx(ctx, w, types.NewInvalidParamError("category_id"))
			return
		}
		q.CategoryID = &v
	}

	// pricing_model：free|freemium|paid|opensource
	if raw := query.Get("pricing_model"); raw != "" {
		if err := types.ValidateEnum("pricing_model", raw, "free", "freemium", "paid", "opensource"); err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
		q.PricingModel = raw
	}

	// is_free（兼容参数）：true → pricing_model IN ('free','freemium')；false → IN ('paid','opensource')
	if raw := query.Get("is_free"); raw != "" {
		switch raw {
		case "true":
			v := true
			q.IsFree = &v
		case "false":
			v := false
			q.IsFree = &v
		default:
			httpx.ErrorCtx(ctx, w, types.NewInvalidParamError("is_free"))
			return
		}
	}

	// difficulty：beginner|intermediate|advanced
	if raw := query.Get("difficulty"); raw != "" {
		if err := types.ValidateEnum("difficulty", raw, "beginner", "intermediate", "advanced"); err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
		q.Difficulty = raw
	}

	// min_rating：可解析为数字（float）；NaN/Inf 视为非法；<=0 不做过滤
	if raw := query.Get("min_rating"); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			httpx.ErrorCtx(ctx, w, types.NewInvalidParamError("min_rating"))
			return
		}
		if v > 0 {
			q.MinRating = &v
		}
	}

	// tag：tool_tags.slug（不存在 / 传中文 name → 200 空列表，不 400）
	q.Tag = query.Get("tag")

	// search：匹配 name / description / aliases / 标签(name|slug) 大小写不敏感包含；空 → 不过滤
	q.Search = query.Get("search")

	// sort_by：hot（缺省）/ popularity（同 hot 的兼容别名）/ rating / created_at / name
	sortBy := query.Get("sort_by")
	if sortBy == "" {
		sortBy = "hot"
	}
	if err := types.ValidateEnum("sort_by", sortBy, "hot", "popularity", "rating", "created_at", "name"); err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if sortBy == "popularity" {
		sortBy = "hot"
	}
	q.SortBy = sortBy

	// order：asc|desc；缺省 name → asc，其它 → desc；tiebreaker 恒 id DESC（在 repo 拼 SQL）
	order := query.Get("order")
	if order == "" {
		if sortBy == "name" {
			order = "asc"
		} else {
			order = "desc"
		}
	}
	if err := types.ValidateEnum("order", order, "asc", "desc"); err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	q.Order = order

	// OptionalAuth 已把 userID 放进 ctx；匿名 = ""（列表项不含 is_favorited）
	userID := middleware.GetUserIDFromContext(ctx)

	tools, total, err := h.svc.ToolList(ctx, q, userID)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	// Apply access control based on user level
	userLevel := middleware.GetUserLevelFromContext(ctx)
	views := service.ToolListView(tools, userLevel)

	// 返回数据（回显实际生效的 page/page_size）
	result := map[string]interface{}{
		"list":      views,
		"total":     total,
		"page":      q.Page,
		"page_size": q.PageSize,
	}

	httpx.OkJsonCtx(ctx, w, types.Success(result))
}

// parseListPage 解析 page：默认 1；非正整数/非整数回落默认值（不 400）。
func parseListPage(raw string) int {
	if raw == "" {
		return 1
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return 1
	}
	return v
}

// parseListPageSize 解析 page_size：默认 20；接受 1..100，>100 截断为 100；非正整数/非整数回落 20（不 400）。
func parseListPageSize(raw string) int {
	if raw == "" {
		return 20
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return 20
	}
	if v > 100 {
		return 100
	}
	return v
}

// ToolRecommend 按职业推荐工具（GET /api/tools/recommend?profession=<id|slug|中文名>）。
// profession 未传且登录 → 读 users.preferences.primary_profession；未匹配/无主职业/匿名无参 →
// 200 {profession:null,list:[],total:0}（不 400/404）。静态段路由，不被 /api/tools/:slug 吃掉。
func (h *ToolServiceHandler) ToolRecommend(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	profession := r.URL.Query().Get("profession")
	// OptionalAuth 已把 userID 放进 ctx；匿名 = ""（list 项不含 is_favorited 键）
	userID := middleware.GetUserIDFromContext(ctx)

	result, err := h.svc.ToolRecommend(ctx, profession, userID)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(result))
}

// ToolComparePlaceholder GET /api/tools/compare：工具对比为 P1 功能，P0 静态占位路由 → HTTP 404 JSON。
// 静态段在 go-zero 搜索树中先于参数段匹配，不会落到 /api/tools/:slug。
func (h *ToolServiceHandler) ToolComparePlaceholder(w http.ResponseWriter, r *http.Request) {
	writeJSONError(w, types.NewNotFoundError("compare not available in P0"))
}

// ToolSearchPlaceholder GET /api/tools/search：P0 统一走 GET /api/tools?search=，本路径为静态占位 → HTTP 404 JSON。
func (h *ToolServiceHandler) ToolSearchPlaceholder(w http.ResponseWriter, r *http.Request) {
	writeJSONError(w, types.NewNotFoundError("search not available; use GET /api/tools?search="))
}

// writeJSONError 用 types.ErrorStatusAndBody 输出统一错误响应（HTTP 状态码 + {code,message}，无 SQL 文本）。
// 直接写响应、不依赖全局 error handler，占位路由在裸 handler 单测里也可用。
func writeJSONError(w http.ResponseWriter, err error) {
	status, body := types.ErrorStatusAndBody(err)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// ToolDetail 工具详情（通过slug）
func (h *ToolServiceHandler) ToolDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// 从URL路径参数获取slug
	slug := r.PathValue("slug")

	// 如果PathValue不可用，尝试从URL path中手动提取
	if slug == "" {
		path := r.URL.Path
		for i := len(path) - 1; i >= 0; i-- {
			if path[i] == '/' {
				slug = path[i+1:]
				break
			}
		}
	}

	if slug == "" {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("缺少工具slug"))
		return
	}

	// T29：旧 slug notion-ai-office 已并入 notion-ai（026 删除重复行），查库前直接 301。
	// go-zero 未注册 HEAD，按 PRD 只用 GET 断言（curl -s -D - -o /dev/null）。
	if slug == "notion-ai-office" {
		http.Redirect(w, r, "/api/tools/notion-ai", http.StatusMovedPermanently)
		return
	}

	// OptionalAuth 已把 userID 放进 ctx；匿名 = ""（详情不含 is_favorited 键）
	userID := middleware.GetUserIDFromContext(ctx)

	res, err := h.svc.ToolDetail(ctx, slug, userID)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	userLevel := middleware.GetUserLevelFromContext(ctx)
	view := service.ToToolDetailView(res, userLevel)

	// T32：SQL 调试响应头（仅环境变量 TOOL_SVC_SQL_DEBUG=1/true 时输出；默认关，不能经 HTTP 参数/header 开启）
	if sqlDebugEnabled() {
		w.Header().Set("X-DB-Query-Count", strconv.Itoa(res.SQLCount))
		w.Header().Set("X-DB-Query-Time-Related-Ms",
			strconv.FormatFloat(float64(res.RelatedQueryTime)/float64(time.Millisecond), 'f', 3, 64))
	}

	httpx.OkJsonCtx(ctx, w, types.Success(view))
}

// sqlDebugEnv SQL 计数/关联耗时响应头开关（T32）：只从进程环境变量读取（默认关），
// 不接受任何 HTTP query / header / cookie 触发。
const sqlDebugEnv = "TOOL_SVC_SQL_DEBUG"

// sqlDebugEnabled 开启条件：环境变量为 "1" 或 "true"（忽略大小写与首尾空白）；其它值/未设置 → 关。
func sqlDebugEnabled() bool {
	v := strings.TrimSpace(os.Getenv(sqlDebugEnv))
	return v == "1" || strings.EqualFold(v, "true")
}

// ToolDetailByID 工具详情（通过id）
func (h *ToolServiceHandler) ToolDetailByID(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// 从URL路径参数获取ID
	idStr := r.PathValue("id")

	// 如果PathValue不可用，尝试从URL path中手动提取
	if idStr == "" {
		path := r.URL.Path
		for i := len(path) - 1; i >= 0; i-- {
			if path[i] == '/' {
				idStr = path[i+1:]
				break
			}
		}
	}

	if idStr == "" {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("缺少工具ID"))
		return
	}

	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		httpx.ErrorCtx(ctx, w, fmt.Errorf("无效的工具ID"))
		return
	}

	// OptionalAuth 已把 userID 放进 ctx；匿名 = ""（详情不含 is_favorited 键）
	userID := middleware.GetUserIDFromContext(ctx)

	res, err := h.svc.ToolDetailByID(ctx, uint(id), userID)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	userLevel := middleware.GetUserLevelFromContext(ctx)
	view := service.ToToolByIDView(res, userLevel)
	httpx.OkJsonCtx(ctx, w, types.Success(view))
}
