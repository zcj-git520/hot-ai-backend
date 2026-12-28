package service

import (
	"context"
	"errors"
	"hot-ai-backend/internal/access"
	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/types"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// ToolService 工具服务
type ToolService struct {
	repo *repository.ToolRepository
}

// NewToolService 创建工具服务
func NewToolService(repo *repository.ToolRepository) *ToolService {
	return &ToolService{repo: repo}
}

// CategoryList 获取工具类别列表
func (s *ToolService) CategoryList(ctx context.Context) ([]models.ToolCategory, error) {
	return s.repo.GetCategories()
}

// ToolListQuery 列表查询条件（= repository.ToolListQuery，便于 handler 直接构造）
type ToolListQuery = repository.ToolListQuery

// toolProfessionChipLimit 列表每项 profession_chips 最多返回的职业数（PRD §5.6/§7.2：截前 3 个）
const toolProfessionChipLimit = 3

// ToolList 获取工具列表。
// 过滤/排序/分页在 repo（count 与 list 共用同一 WHERE）；随后批量补齐：
//   - tags（标签名数组）+ tag_slugs（等长 slug 数组）
//   - profession_chips（≤3）
//   - is_favorited（仅 userID != "" 时；匿名保持 nil → JSON 不含该键）
//
// 固定 SQL 条数（列表非空时）：匿名 4 条 = count + list + tags + chips；登录 5 条（再 + favorites 批量查询）。
func (s *ToolService) ToolList(ctx context.Context, q repository.ToolListQuery, userID string) ([]models.Tool, int64, error) {
	// 防御性归一化（handler 已校验；service 被其它调用方直接使用时也保持一致）
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 {
		q.PageSize = 20
	}
	if q.PageSize > 100 {
		q.PageSize = 100
	}
	if q.SortBy == "" || q.SortBy == "popularity" {
		q.SortBy = "hot"
	}
	if q.Order != "asc" && q.Order != "desc" {
		if q.SortBy == "name" {
			q.Order = "asc"
		} else {
			q.Order = "desc"
		}
	}

	tools, total, err := s.repo.GetTools(q)
	if err != nil {
		return nil, 0, err
	}
	if len(tools) == 0 {
		return tools, total, nil
	}

	ids := make([]uint, 0, len(tools))
	for i := range tools {
		ids = append(ids, tools[i].ID)
	}

	// 1) 批量标签（名称 + slug 按位对应）
	tagMap, err := s.repo.GetToolTagsBatch(ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range tools {
		pairs := tagMap[tools[i].ID]
		names := make([]string, 0, len(pairs))
		slugs := make([]string, 0, len(pairs))
		for _, p := range pairs {
			names = append(names, p.Name)
			slugs = append(slugs, p.Slug)
		}
		tools[i].Tags = names
		tools[i].TagSlugs = slugs
	}

	// 2) 批量 profession_chips（≤3）
	chipMap, err := s.repo.GetToolProfessionChipsBatch(ids, toolProfessionChipLimit)
	if err != nil {
		return nil, 0, err
	}
	for i := range tools {
		chips := chipMap[tools[i].ID]
		if chips == nil {
			chips = []models.ToolProfessionChip{}
		}
		tools[i].ProfessionChips = chips
	}

	// 3) 批量 is_favorited（仅登录）
	if userID != "" {
		favMap, err := s.repo.GetFavoriteToolIDs(userID, ids)
		if err != nil {
			return nil, 0, err
		}
		for i := range tools {
			fav := favMap[tools[i].ID]
			tools[i].IsFavorited = &fav
		}
	}

	return tools, total, nil
}

// ToolRecommendResult GET /api/tools/recommend 的 data 结构：
// profession 未匹配/无主职业/匿名无参时为 null（键恒存在）；list 恒为数组（空为 []）；total == len(list)。
type ToolRecommendResult struct {
	Profession *models.ToolRecommendProfession `json:"profession"`
	List       []models.ToolRecommendItem      `json:"list"`
	Total      int                             `json:"total"`
}

func emptyToolRecommendResult() *ToolRecommendResult {
	return &ToolRecommendResult{
		Profession: nil,
		List:       make([]models.ToolRecommendItem, 0),
		Total:      0,
	}
}

// ToolRecommend 按职业推荐工具（GET /api/tools/recommend?profession=<id|slug|中文名>）。
//   - profession 非空（也接受 "1" 这类 id）→ 匹配 professions（status=1）；匹配不到 → {profession:null,list:[],total:0}（200，不 400/404）；
//   - profession 为空且登录 → 读 users.preferences.primary_profession（自由文本）再匹配；
//   - profession 为空且匿名 → 直接返回空结果，不查库。
//
// list[] 含 scene_label / reason / sort_order（来自 profession_tool_relation），tags/tag_slugs 批量补齐；
// 登录时批量 is_favorited（匿名不含该键）；不含 profession_chips。
// SQL 条数固定：带 profession 命中 = 职业 + 列表 + 批量 tags（登录再 + favorites）；无参数登录最多 5 条。
func (s *ToolService) ToolRecommend(ctx context.Context, profession string, userID string) (*ToolRecommendResult, error) {
	keyword := strings.TrimSpace(profession)

	// 未传 profession：登录时读主职业；匿名直接空集（不查库）
	if keyword == "" {
		if userID == "" {
			return emptyToolRecommendResult(), nil
		}
		pref, err := s.repo.GetUserPrimaryProfession(userID)
		if err != nil {
			// 推荐条属非关键区块：读偏好失败按「无主职业」降级为空集（不 500）
			logx.Errorf("recommend read user primary_profession failed user_id=%s: %v", userID, err)
			return emptyToolRecommendResult(), nil
		}
		keyword = strings.TrimSpace(pref)
		if keyword == "" {
			return emptyToolRecommendResult(), nil
		}
	}

	prof, err := s.repo.FindProfession(keyword)
	if err != nil {
		return nil, err
	}
	if prof == nil {
		return emptyToolRecommendResult(), nil
	}

	items, err := s.repo.GetProfessionRecommendedTools(prof.ID)
	if err != nil {
		return nil, err
	}
	result := &ToolRecommendResult{Profession: prof, List: items, Total: len(items)}
	if len(items) == 0 {
		return result, nil
	}

	ids := make([]uint, 0, len(items))
	for i := range items {
		ids = append(ids, items[i].ID)
	}

	// 批量标签（名称 + slug 按位对应，与列表同口径）
	tagMap, err := s.repo.GetToolTagsBatch(ids)
	if err != nil {
		return nil, err
	}
	for i := range items {
		pairs := tagMap[items[i].ID]
		names := make([]string, 0, len(pairs))
		slugs := make([]string, 0, len(pairs))
		for _, p := range pairs {
			names = append(names, p.Name)
			slugs = append(slugs, p.Slug)
		}
		items[i].Tags = names
		items[i].TagSlugs = slugs
	}

	// 批量 is_favorited（仅登录）
	if userID != "" {
		favMap, err := s.repo.GetFavoriteToolIDs(userID, ids)
		if err != nil {
			return nil, err
		}
		for i := range items {
			fav := favMap[items[i].ID]
			items[i].IsFavorited = &fav
		}
	}

	result.List = items
	return result, nil
}

// ToolDetailResult 工具详情聚合结果：主记录 + 关联区块 + is_favorited（仅登录时非 nil）+ 调试统计（T32）。
type ToolDetailResult struct {
	Tool   *models.Tool
	Extras repository.ToolDetailExtras
	// SQLCount 本次详情请求执行/尝试的 SQL 总数：
	// 主查询 1 + 关联区块 4（+ 登录时 favorites 1）→ 未登录 5 / 已登录 6。
	SQLCount int
	// RelatedQueryTime 4 个关联查询（professions / articles / paths+chapters / tools）累计执行耗时。
	RelatedQueryTime time.Duration
}

// ToolDetail 获取工具详情（GET /api/tools/:slug）：
// 主查询（含 tags/tag_slugs）+ 4 个关联区块（并发，单块失败只降级该块为 []）+ is_favorited（登录时）。
// 不存在 / 下线 / 已删 → types.NewNotFoundError("tool not found")（HTTP 404 JSON）。
// SQL 条数：未登录 5 条（主查询 1 + 关联 4）；已登录 6 条（+favorites 1）。
func (s *ToolService) ToolDetail(ctx context.Context, slug string, userID string) (*ToolDetailResult, error) {
	tool, err := s.repo.GetToolDetailBySlug(slug)
	if err != nil {
		return nil, mapToolDetailError(err)
	}
	extras := s.repo.GetToolDetailExtras(tool.ID, userID)
	return &ToolDetailResult{
		Tool:             tool,
		Extras:           extras,
		SQLCount:         1 + extras.SQLCount, // 主查询 1 + extras（关联 4 + 登录 favorites 1）
		RelatedQueryTime: extras.RelatedQueryTime,
	}, nil
}

// ToolDetailByID 根据 ID 获取工具详情（GET /api/tools/id/:id）：
// 字段变化同 :slug（is_online 修正、无 popularity、去写副作用、tags/tag_slugs、登录时 is_favorited、404 条件），
// 但不查也不返回任何 related_*。SQL 条数：未登录 1 条；已登录 2 条（+favorites）。
func (s *ToolService) ToolDetailByID(ctx context.Context, id uint, userID string) (*ToolDetailResult, error) {
	tool, err := s.repo.GetToolDetailByID(id)
	if err != nil {
		return nil, mapToolDetailError(err)
	}
	res := &ToolDetailResult{Tool: tool, Extras: repository.NewToolDetailExtras(), SQLCount: 1}
	if userID != "" {
		fav := false
		if v, err := s.repo.IsToolFavorited(userID, tool.ID); err != nil {
			// 收藏查询失败降级为 false（登录时 is_favorited 键仍存在且为 boolean）
			logx.Errorf("detail is_favorited failed tool_id=%d: %v", tool.ID, err)
		} else {
			fav = v
		}
		res.Extras.IsFavorited = &fav
		res.SQLCount++ // favorites 1 条
	}
	return res, nil
}

// mapToolDetailError 把 repo 的 ErrToolNotFound 映射为 404 JSON 错误；其余错误原样返回（统一错误处理→500）。
func mapToolDetailError(err error) error {
	if errors.Is(err, repository.ErrToolNotFound) {
		return types.NewNotFoundError("tool not found")
	}
	return err
}

// ToolView 工具列表项响应 (含 access 决策)
type ToolView struct {
	*models.Tool
	IsLocked          bool                  `json:"is_locked"`
	RequiredLevel     int                   `json:"required_level,omitempty"`
	RequiredLevelName string                `json:"required_level_name,omitempty"`
	Locked            *access.LockedContent `json:"locked,omitempty"`
}

// applyToolAccess 计算 access 决策（列表/详情共用）；不允许时截断 description 并给出锁定占位。
func applyToolAccess(t *models.Tool, userLevel int) (isLocked bool, requiredLevel int, requiredLevelName string, locked *access.LockedContent) {
	decision := access.Decide(userLevel, t.AccessLevel)
	if decision.Allow {
		return false, 0, "", nil
	}
	preview, _ := access.TruncateContent(t.Description, access.GuestPreviewChars)
	t.Description = preview
	lp := access.LockedPlaceholder("工具", t.AccessLevel)
	return true, t.AccessLevel, access.LevelName(t.AccessLevel), &lp
}

// ToToolView 把 Tool 包成 view，根据 userLevel 算 access
func ToToolView(t *models.Tool, userLevel int) *ToolView {
	v := &ToolView{Tool: t}
	v.IsLocked, v.RequiredLevel, v.RequiredLevelName, v.Locked = applyToolAccess(t, userLevel)
	return v
}

// ToolDetailView GET /api/tools/:slug 响应：Tool 字段 + access 决策 + 5 个关联区块（恒存在，空为 []）。
// 详情不返回列表专用的 profession_chips：外层同名字段覆盖嵌入的 models.Tool.ProfessionChips，
// 恒为 nil + omitempty → JSON 不含该键。
type ToolDetailView struct {
	*models.Tool
	ProfessionChips    []models.ToolProfessionChip    `json:"profession_chips,omitempty"`
	IsLocked           bool                           `json:"is_locked"`
	RequiredLevel      int                            `json:"required_level,omitempty"`
	RequiredLevelName  string                         `json:"required_level_name,omitempty"`
	Locked             *access.LockedContent          `json:"locked,omitempty"`
	RelatedProfessions []models.ToolRelatedProfession `json:"related_professions"`
	RelatedArticles    []models.ToolRelatedArticle    `json:"related_articles"`
	RelatedPaths       []models.ToolRelatedPath       `json:"related_paths"`
	RelatedChapters    []models.ToolRelatedChapter    `json:"related_chapters"`
	RelatedTools       []models.ToolRelatedTool       `json:"related_tools"`
}

// ToolByIDView GET /api/tools/id/:id 响应：与详情同字段变化，但没有任何 related_*（profession_chips 同样不输出）。
type ToolByIDView struct {
	*models.Tool
	ProfessionChips   []models.ToolProfessionChip `json:"profession_chips,omitempty"`
	IsLocked          bool                        `json:"is_locked"`
	RequiredLevel     int                         `json:"required_level,omitempty"`
	RequiredLevelName string                      `json:"required_level_name,omitempty"`
	Locked            *access.LockedContent       `json:"locked,omitempty"`
}

// ToToolDetailView 组装 GET /api/tools/:slug 响应：is_favorited 取 Extras（匿名 nil → 不含该键）；
// related_* 恒为数组（非 nil）。
func ToToolDetailView(res *ToolDetailResult, userLevel int) *ToolDetailView {
	t := res.Tool
	t.IsFavorited = res.Extras.IsFavorited
	v := &ToolDetailView{
		Tool:               t,
		RelatedProfessions: res.Extras.RelatedProfessions,
		RelatedArticles:    res.Extras.RelatedArticles,
		RelatedPaths:       res.Extras.RelatedPaths,
		RelatedChapters:    res.Extras.RelatedChapters,
		RelatedTools:       res.Extras.RelatedTools,
	}
	if v.RelatedProfessions == nil {
		v.RelatedProfessions = []models.ToolRelatedProfession{}
	}
	if v.RelatedArticles == nil {
		v.RelatedArticles = []models.ToolRelatedArticle{}
	}
	if v.RelatedPaths == nil {
		v.RelatedPaths = []models.ToolRelatedPath{}
	}
	if v.RelatedChapters == nil {
		v.RelatedChapters = []models.ToolRelatedChapter{}
	}
	if v.RelatedTools == nil {
		v.RelatedTools = []models.ToolRelatedTool{}
	}
	v.IsLocked, v.RequiredLevel, v.RequiredLevelName, v.Locked = applyToolAccess(t, userLevel)
	return v
}

// ToToolByIDView 组装 GET /api/tools/id/:id 响应（无 related_*）。
func ToToolByIDView(res *ToolDetailResult, userLevel int) *ToolByIDView {
	t := res.Tool
	t.IsFavorited = res.Extras.IsFavorited
	v := &ToolByIDView{Tool: t}
	v.IsLocked, v.RequiredLevel, v.RequiredLevelName, v.Locked = applyToolAccess(t, userLevel)
	return v
}

// ToolListView 给列表里每条工具打 is_locked 标签
func ToolListView(tools []models.Tool, userLevel int) []ToolView {
	out := make([]ToolView, 0, len(tools))
	for i := range tools {
		v := ToolView{Tool: &tools[i]}
		decision := access.Decide(userLevel, tools[i].AccessLevel)
		v.IsLocked = !decision.Allow
		if !decision.Allow {
			v.RequiredLevel = tools[i].AccessLevel
			v.RequiredLevelName = access.LevelName(tools[i].AccessLevel)
		}
		out = append(out, v)
	}
	return out
}
