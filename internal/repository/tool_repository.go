package repository

import (
	"database/sql"
	"encoding/json"
	"hot-ai-backend/internal/models"
	"math"
	"strings"

	"github.com/zeromicro/go-zero/core/logx"
)

// ToolRepository 工具仓储
type ToolRepository struct {
	db *sql.DB
}

// NewToolRepository 创建工具仓储
func NewToolRepository(db *sql.DB) *ToolRepository {
	return &ToolRepository{db: db}
}

// GetCategories 获取所有工具类别（仅返回至少 1 个在线工具的分类，每项附 tool_count）
// 在线口径与列表一致：tools.deleted_at IS NULL AND tools.status = 1 AND tools.is_online = 1；
// 0 工具的分类（如「其他类」）不返回（PRD §5.6/§7.2）。
func (r *ToolRepository) GetCategories() ([]models.ToolCategory, error) {
	query := "SELECT tc.id, tc.name, tc.slug, tc.icon, tc.description, tc.sort_order, tc.featured, tc.status, tc.created_at, tc.updated_at, tc.deleted_at, COUNT(*) AS tool_count " +
		"FROM tool_categories tc " +
		"JOIN tools t ON t.category_id = tc.id AND t.deleted_at IS NULL AND t.status = 1 AND t.is_online = 1 " +
		"WHERE tc.deleted_at IS NULL AND tc.status = 1 " +
		"GROUP BY tc.id, tc.name, tc.slug, tc.icon, tc.description, tc.sort_order, tc.featured, tc.status, tc.created_at, tc.updated_at, tc.deleted_at " +
		"ORDER BY tc.sort_order"

	rows, err := r.db.Query(query)
	if err != nil {
		logx.Errorf("Query tool_categories error: %v", err)
		return nil, err
	}
	defer rows.Close()

	var categories = make([]models.ToolCategory, 0)
	for rows.Next() {
		var cat models.ToolCategory
		var icon, description sql.NullString
		err := rows.Scan(&cat.ID, &cat.Name, &cat.Slug, &icon, &description, &cat.SortOrder, &cat.Featured, &cat.Status, &cat.CreatedAt, &cat.UpdatedAt, &cat.DeletedAt, &cat.ToolCount)
		if err != nil {
			logx.Errorf("Scan tool_category error: %v", err)
			continue
		}
		cat.Icon = icon.String
		cat.Description = description.String
		categories = append(categories, cat)
	}
	if err := rows.Err(); err != nil {
		logx.Errorf("Iterate tool_categories error: %v", err)
		return nil, err
	}

	return categories, nil
}

// ToolListQuery 工具列表查询条件（handler 校验/归一化后，经 service 传入 repo）。
// 所有字段均已由上层校验为合法值；repo 再做防御性兜底。
type ToolListQuery struct {
	CategoryID   *int     // category_id（任意整数按精确匹配；负数不可能命中 → 空列表）
	PricingModel string   // free|freemium|paid|opensource
	IsFree       *bool    // true → pricing_model IN ('free','freemium')；false → IN ('paid','opensource')
	Difficulty   string   // beginner|intermediate|advanced
	MinRating    *float64 // >0 生效
	Tag          string   // tool_tags.slug
	Search       string   // name / description / aliases / 标签(name|slug) 大小写不敏感包含
	SortBy       string   // hot | rating | created_at | name（popularity 已在上层归一化为 hot）
	Order        string   // asc | desc
	Page         int      // >=1
	PageSize     int      // 1..100
}

// toolListSelectColumns 列表 SELECT 列（与 scanToolListRow 顺序严格一致）。
// 说明：不再读旧 tools.tags / tools.popularity 列（列保留不 DROP，但接口不返回 popularity）。
const toolListSelectColumns = "tools.id, tools.name, tools.slug, tools.icon, tools.description, " +
	"tools.official_url, tools.documentation_url, tools.pricing, tools.pricing_description, " +
	"tools.category_id, COALESCE(tc.name, '') AS category_name, tools.difficulty, " +
	"tools.rating, tools.review_count, tools.view_count, tools.featured, tools.status, " +
	"tools.external_id, tools.created_by, tools.updated_by, tools.created_at, tools.updated_at, " +
	"tools.deleted_at, tools.is_online, tools.access_level, " +
	"COALESCE(tools.pricing_model, '') AS pricing_model, tools.use_cases, tools.hot_rank, tools.aliases"

// escapeLikePattern 转义 LIKE 通配符（配合 SQL 中 ESCAPE '!'），保证搜索词按字面包含匹配。
func escapeLikePattern(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

// buildToolListWhere 构造列表/计数共用的 WHERE 与参数（过滤口径完全一致）。
func buildToolListWhere(q ToolListQuery) (string, []interface{}) {
	where := []string{"tools.deleted_at IS NULL", "tools.status = 1", "tools.is_online = 1"}
	args := make([]interface{}, 0, 8)

	if q.CategoryID != nil {
		if *q.CategoryID < 0 {
			// tools.category_id 是 INT UNSIGNED：负数不可能命中，直接恒假（避免无符号列与负数比较）
			where = append(where, "1 = 0")
		} else {
			where = append(where, "tools.category_id = ?")
			args = append(args, *q.CategoryID)
		}
	}
	if q.PricingModel != "" {
		where = append(where, "tools.pricing_model = ?")
		args = append(args, q.PricingModel)
	}
	if q.IsFree != nil {
		if *q.IsFree {
			where = append(where, "tools.pricing_model IN ('free','freemium')")
		} else {
			where = append(where, "tools.pricing_model IN ('paid','opensource')")
		}
	}
	if q.Difficulty != "" {
		where = append(where, "tools.difficulty = ?")
		args = append(args, q.Difficulty)
	}
	if q.MinRating != nil && *q.MinRating > 0 {
		where = append(where, "tools.rating >= ?")
		args = append(args, *q.MinRating)
	}
	if q.Tag != "" {
		// tag 取 tool_tags.slug（精确匹配；不存在 / 传中文 name → 空列表）
		where = append(where, "EXISTS (SELECT 1 FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id AND tt.slug = ?)")
		args = append(args, q.Tag)
	}
	if q.Search != "" {
		// 匹配 tools.name / tools.description / tools.aliases / 标签(tool_tags.name 或 slug)，
		// 大小写不敏感包含（name/description/标签列 collation 为 utf8mb4_unicode_ci）；
		// tools.aliases 是 JSON 列（MariaDB 下为 utf8mb4_bin 的 LONGTEXT），显式 CAST + COLLATE 保证大小写不敏感；
		// 不搜 use_cases。
		pattern := "%" + escapeLikePattern(q.Search) + "%"
		where = append(where, "(tools.name LIKE ? ESCAPE '!' OR tools.description LIKE ? ESCAPE '!' "+
			"OR CONVERT(tools.aliases USING utf8mb4) COLLATE utf8mb4_unicode_ci LIKE ? ESCAPE '!' "+
			"OR EXISTS (SELECT 1 FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id WHERE tr.tool_id = tools.id AND (tt.name LIKE ? ESCAPE '!' OR tt.slug LIKE ? ESCAPE '!')))")
		args = append(args, pattern, pattern, pattern, pattern, pattern)
	}

	return strings.Join(where, " AND "), args
}

// buildToolListOrderBy 排序：主键按 sort_by + order，tiebreaker 恒 tools.id DESC。
func buildToolListOrderBy(sortBy, order string) string {
	dir := "DESC"
	if strings.EqualFold(order, "asc") {
		dir = "ASC"
	}
	switch sortBy {
	case "name":
		// 列 collation 为 utf8mb4_unicode_ci：大小写不敏感，不做拼音
		return "tools.name " + dir + ", tools.id DESC"
	case "created_at", "rating":
		// P0 无评测数据：rating 排序等价于最新（created_at, id DESC）
		return "tools.created_at " + dir + ", tools.id DESC"
	default: // hot（含兼容别名 popularity，已在上层归一化为 hot）
		return "tools.hot_rank " + dir + ", tools.id DESC"
	}
}

// GetTools 获取工具列表（过滤/排序/分页 + 计数；count 与 list 共用同一套 WHERE）。
// tags / tag_slugs / profession_chips / is_favorited 由 service 批量补齐（避免 N+1）。
func (r *ToolRepository) GetTools(q ToolListQuery) ([]models.Tool, int64, error) {
	whereSQL, args := buildToolListWhere(q)

	var total int64
	if err := r.db.QueryRow("SELECT COUNT(*) FROM tools WHERE "+whereSQL, args...).Scan(&total); err != nil {
		logx.Errorf("Query tools count error: %v", err)
		return nil, 0, err
	}

	page := q.Page
	if page < 1 {
		page = 1
	}
	pageSize := q.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	// 防 int64 溢出：page 极大时 offset 取 MaxInt64（查询结果自然为空）
	var offset int64
	if page > 1 {
		if int64(page)-1 > math.MaxInt64/int64(pageSize) {
			offset = math.MaxInt64
		} else {
			offset = (int64(page) - 1) * int64(pageSize)
		}
	}

	query := "SELECT " + toolListSelectColumns + " FROM tools " +
		"LEFT JOIN tool_categories tc ON tc.id = tools.category_id " +
		"WHERE " + whereSQL +
		" ORDER BY " + buildToolListOrderBy(q.SortBy, q.Order) +
		" LIMIT ? OFFSET ?"
	listArgs := make([]interface{}, 0, len(args)+2)
	listArgs = append(listArgs, args...)
	listArgs = append(listArgs, pageSize, offset)

	rows, err := r.db.Query(query, listArgs...)
	if err != nil {
		logx.Errorf("Query tools error: %v", err)
		return nil, 0, err
	}
	defer rows.Close()

	tools := make([]models.Tool, 0)
	for rows.Next() {
		tool, err := scanToolListRow(rows)
		if err != nil {
			logx.Errorf("Scan tool error: %v", err)
			return nil, 0, err
		}
		tools = append(tools, *tool)
	}
	if err := rows.Err(); err != nil {
		logx.Errorf("Iterate tools error: %v", err)
		return nil, 0, err
	}

	return tools, total, nil
}

// toolScanHolders 列表/详情共用的扫描临时变量（可空列 / JSON 列）。
type toolScanHolders struct {
	icon, description, officialURL, docURL     sql.NullString
	pricing, pricingDesc, categoryName, pmodel sql.NullString
	useCases, aliases                          sql.NullString
}

// toolScanDest 返回与 toolListSelectColumns 顺序严格一致的 29 个扫描目标；
// 详情主查询在末尾追加 tag_names / tag_slugs 两列（见 tool_detail.go）。
func toolScanDest(tool *models.Tool, h *toolScanHolders) []interface{} {
	return []interface{}{
		&tool.ID, &tool.Name, &tool.Slug, &h.icon, &h.description,
		&h.officialURL, &h.docURL, &h.pricing, &h.pricingDesc,
		&tool.CategoryID, &h.categoryName, &tool.Difficulty,
		&tool.Rating, &tool.ReviewCount, &tool.ViewCount, &tool.Featured, &tool.Status,
		&tool.ExternalID, &tool.CreatedBy, &tool.UpdatedBy, &tool.CreatedAt, &tool.UpdatedAt,
		&tool.DeletedAt, &tool.IsOnline, &tool.AccessLevel,
		&h.pmodel, &h.useCases, &tool.HotRank, &h.aliases,
	}
}

// applyToolScanHolders 把临时变量回填到 Tool；tags/tag_slugs/chips 先置非 nil 空值，
// 保证无关联时 JSON 为 [] 而非 null（tags/tag_slugs 由调用方按场景补齐）。
func applyToolScanHolders(tool *models.Tool, h *toolScanHolders) {
	tool.Icon = h.icon.String
	tool.Description = h.description.String
	tool.OfficialURL = h.officialURL.String
	tool.DocumentationURL = h.docURL.String
	tool.Pricing = h.pricing.String
	tool.PricingDesc = h.pricingDesc.String
	tool.CategoryName = h.categoryName.String
	tool.PricingModel = h.pmodel.String
	tool.UseCases = parseJSONStringArray(h.useCases)
	tool.Aliases = parseJSONStringArray(h.aliases)
	tool.Tags = []string{}
	tool.TagSlugs = []string{}
	tool.ProfessionChips = []models.ToolProfessionChip{}
}

// scanToolListRow 按 toolListSelectColumns 的顺序扫描一行。
// 可空字符串列用 sql.NullString；use_cases/aliases JSON 列解析为 string[]（NULL/非法 → [] 非 nil）。
func scanToolListRow(rows *sql.Rows) (*models.Tool, error) {
	var tool models.Tool
	var h toolScanHolders
	if err := rows.Scan(toolScanDest(&tool, &h)...); err != nil {
		return nil, err
	}
	applyToolScanHolders(&tool, &h)
	return &tool, nil
}

// parseJSONStringArray 解析 JSON 字符串数组列；NULL / 空 / "null" / 非法值 → 非 nil 空切片。
func parseJSONStringArray(raw sql.NullString) []string {
	out := []string{}
	if !raw.Valid {
		return out
	}
	text := strings.TrimSpace(raw.String)
	if text == "" || text == "null" {
		return out
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return []string{}
	}
	if out == nil {
		return []string{}
	}
	return out
}
