package repository

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"hot-ai-backend/internal/models"
)

// 按职业推荐工具（GET /api/tools/recommend?profession=，T8）仓储实现。
//
// SQL 条数固定、无 N+1：
//   - 带 profession 参数命中：职业查询 1 + 列表 1 + 批量 tags 1（登录再 + favorites 1）
//   - 无参数登录：users.preferences 1 + 职业查询 1 + 列表 1 + 批量 tags 1 + favorites 1
//   - 匿名无参 / 未匹配：0 或 1 条（不查列表/tags/favorites）

// FindProfession 按 id（纯整数）/ slug / 中文名 匹配已发布职业（professions.status = 1）。
// 匹配不到返回 (nil, nil)（上层返回 200 {profession:null,list:[],total:0}，不 400/404）。
// 只有参数为纯非负整数时才拼 id 条件，避免字符串与 INT 列隐式转换。
func (r *ToolRepository) FindProfession(keyword string) (*models.ToolRecommendProfession, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}

	var (
		row *sql.Row
	)
	if id, err := strconv.ParseUint(keyword, 10, 64); err == nil {
		query := "SELECT id, name, slug, risk_level, risk_score FROM professions " +
			"WHERE status = 1 AND (id = ? OR slug = ? OR name = ?) LIMIT 1"
		row = r.db.QueryRow(query, id, keyword, keyword)
	} else {
		query := "SELECT id, name, slug, risk_level, risk_score FROM professions " +
			"WHERE status = 1 AND (slug = ? OR name = ?) LIMIT 1"
		row = r.db.QueryRow(query, keyword, keyword)
	}

	var p models.ToolRecommendProfession
	if err := row.Scan(&p.ID, &p.Name, &p.Slug, &p.RiskLevel, &p.RiskScore); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &p, nil
}

// GetUserPrimaryProfession 读取 users.preferences JSON 的 primary_profession（自由文本职业名）。
// 用户不存在 / 未填 / NULL / 非法 JSON → ""（不报错）；userID 为空不查库。
func (r *ToolRepository) GetUserPrimaryProfession(userID string) (string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", nil
	}

	var raw sql.NullString
	err := r.db.QueryRow("SELECT preferences FROM users WHERE id = ? LIMIT 1", userID).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	text := strings.TrimSpace(raw.String)
	if !raw.Valid || text == "" || text == "null" {
		return "", nil
	}

	var prefs struct {
		PrimaryProfession string `json:"primary_profession"`
	}
	if err := json.Unmarshal([]byte(text), &prefs); err != nil {
		return "", nil
	}
	return strings.TrimSpace(prefs.PrimaryProfession), nil
}

// GetProfessionRecommendedTools 职业 → 推荐工具列表：
//   - 与列表同口径的 29 列（toolListSelectColumns）+ ptr.scene_label / ptr.reason / ptr.sort_order；
//   - JOIN tools 过滤在线（tools.status=1 AND tools.is_online=1 AND tools.deleted_at IS NULL）；
//   - LEFT JOIN tool_categories 取 category_name；
//   - WHERE ptr.profession_id = ? ORDER BY ptr.sort_order ASC, tools.id ASC。
//
// tags / tag_slugs / is_favorited 由 service 批量补齐；恒返回非 nil 切片。
func (r *ToolRepository) GetProfessionRecommendedTools(professionID uint) ([]models.ToolRecommendItem, error) {
	query := "SELECT " + toolListSelectColumns + ", ptr.scene_label, ptr.reason, ptr.sort_order " +
		"FROM profession_tool_relation ptr " +
		"JOIN tools ON tools.id = ptr.tool_id AND tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL " +
		"LEFT JOIN tool_categories tc ON tc.id = tools.category_id " +
		"WHERE ptr.profession_id = ? " +
		"ORDER BY ptr.sort_order ASC, tools.id ASC"

	rows, err := r.db.Query(query, professionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.ToolRecommendItem, 0)
	for rows.Next() {
		var (
			tool       models.Tool
			h          toolScanHolders
			sceneLabel string
			reason     string
			sortOrder  int
		)
		dest := append(toolScanDest(&tool, &h), &sceneLabel, &reason, &sortOrder)
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		applyToolScanHolders(&tool, &h)
		out = append(out, models.ToolRecommendItem{
			ID:           tool.ID,
			Name:         tool.Name,
			Slug:         tool.Slug,
			Icon:         tool.Icon,
			Description:  tool.Description,
			CategoryID:   tool.CategoryID,
			CategoryName: tool.CategoryName,
			Difficulty:   tool.Difficulty,
			PricingModel: tool.PricingModel,
			UseCases:     tool.UseCases,
			Tags:         tool.Tags,
			TagSlugs:     tool.TagSlugs,
			Rating:       tool.Rating,
			ReviewCount:  tool.ReviewCount,
			ViewCount:    tool.ViewCount,
			HotRank:      tool.HotRank,
			Aliases:      tool.Aliases,
			Featured:     tool.Featured,
			IsOnline:     tool.IsOnline,
			SceneLabel:   sceneLabel,
			Reason:       reason,
			SortOrder:    sortOrder,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
