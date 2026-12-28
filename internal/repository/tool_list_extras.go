package repository

import (
	"strconv"
	"strings"

	"hot-ai-backend/internal/models"
)

// 列表页的批量补充查询（避免 N+1）：
//   - GetToolTagsBatch            tags（标签名）+ tag_slugs（等长 slug 数组）
//   - GetToolProfessionChipsBatch profession_chips（≤3：profession_tool_relation JOIN professions，p.status = 1）
//   - GetFavoriteToolIDs          is_favorited（仅登录；favorites.type='tool'，target_id = tools.id 字符串）
//
// 三个方法都只在列表非空时由 service 调用，整页 SQL 条数固定：
//   匿名 = count + list + tags + chips（4 条）；登录 = 再 + favorites（5 条）。

// ToolTagPair 标签名 + slug（同一 tag 行，按位对应）。
type ToolTagPair struct {
	Name string
	Slug string
}

// inClauseArgs 生成 "?,?,?" 占位符与对应参数。
func inClauseArgs(ids []uint) (string, []interface{}) {
	placeholders := make([]string, len(ids))
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	return strings.Join(placeholders, ","), args
}

// GetToolTagsBatch 批量取工具标签（tool_tag_relations JOIN tool_tags）。
// 顺序固定为 tool_tag_relations.tag_id ASC：tags 与 tag_slugs 按位对应（tags[i].slug == tag_slugs[i]）。
// 返回 map[toolID][]ToolTagPair；没有标签的工具不在 map 中（调用方按空切片处理）。
func (r *ToolRepository) GetToolTagsBatch(toolIDs []uint) (map[uint][]ToolTagPair, error) {
	out := make(map[uint][]ToolTagPair, len(toolIDs))
	if len(toolIDs) == 0 {
		return out, nil
	}

	placeholders, args := inClauseArgs(toolIDs)
	query := "SELECT tr.tool_id, tt.name, tt.slug " +
		"FROM tool_tag_relations tr JOIN tool_tags tt ON tt.id = tr.tag_id " +
		"WHERE tr.tool_id IN (" + placeholders + ") " +
		"ORDER BY tr.tool_id ASC, tr.tag_id ASC"

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var toolID uint
		var pair ToolTagPair
		if err := rows.Scan(&toolID, &pair.Name, &pair.Slug); err != nil {
			return nil, err
		}
		out[toolID] = append(out[toolID], pair)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetToolProfessionChipsBatch 批量取 profession_chips（每个工具最多 limitPerTool 个，通常 3）。
// 数据源：profession_tool_relation JOIN professions（仅 status=1 的已发布职业）；
// 排序：profession_tool_relation.sort_order ASC, profession_tool_relation.id ASC。
// 返回 map[toolID][]models.ToolProfessionChip；没有关联的工具不在 map 中。
func (r *ToolRepository) GetToolProfessionChipsBatch(toolIDs []uint, limitPerTool int) (map[uint][]models.ToolProfessionChip, error) {
	out := make(map[uint][]models.ToolProfessionChip, len(toolIDs))
	if len(toolIDs) == 0 {
		return out, nil
	}

	placeholders, args := inClauseArgs(toolIDs)
	query := "SELECT ptr.tool_id, p.id, p.name, p.slug, p.risk_level, p.risk_score, ptr.scene_label, ptr.reason " +
		"FROM profession_tool_relation ptr JOIN professions p ON p.id = ptr.profession_id " +
		"WHERE ptr.tool_id IN (" + placeholders + ") AND p.status = 1 " +
		"ORDER BY ptr.tool_id ASC, ptr.sort_order ASC, ptr.id ASC"

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			toolID uint
			chip   models.ToolProfessionChip
		)
		if err := rows.Scan(&toolID, &chip.ID, &chip.Name, &chip.Slug, &chip.RiskLevel, &chip.RiskScore, &chip.SceneLabel, &chip.Reason); err != nil {
			return nil, err
		}
		if limitPerTool > 0 && len(out[toolID]) >= limitPerTool {
			continue
		}
		out[toolID] = append(out[toolID], chip)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetFavoriteToolIDs 一次查询 userID 在给定工具里的收藏（favorites.type='tool'），
// 返回已收藏的 tool id 集合（favorites.target_id 存的是 tools.id 字符串）。
func (r *ToolRepository) GetFavoriteToolIDs(userID string, toolIDs []uint) (map[uint]bool, error) {
	out := make(map[uint]bool)
	if userID == "" || len(toolIDs) == 0 {
		return out, nil
	}

	// target_id 是 VARCHAR(36)（存 tools.id 的字符串形式），按字符串比较，避免数值隐式转换
	placeholders := make([]string, len(toolIDs))
	args := make([]interface{}, 0, len(toolIDs)+1)
	args = append(args, userID)
	for i, id := range toolIDs {
		placeholders[i] = "?"
		args = append(args, strconv.FormatUint(uint64(id), 10))
	}
	query := "SELECT target_id FROM favorites WHERE user_id = ? AND type = 'tool' AND target_id IN (" + strings.Join(placeholders, ",") + ")"

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var targetID string
		if err := rows.Scan(&targetID); err != nil {
			return nil, err
		}
		if v, err := strconv.ParseUint(strings.TrimSpace(targetID), 10, 64); err == nil {
			out[uint(v)] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
