package repository

import (
	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/models"
)

// 共享的「X → 在线工具」只读查询（T9 content-svc / T11 profession-svc / T12 learning-path-svc 复用）。
//
// 统一在线过滤口径（PRD §7.1）：join tools 时一律
//
//	tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL
//
// 三个服务各自引用本文件的导出函数，保证各处过滤/排序口径一致；不写库、不依赖具体服务的 view。

// OnlineToolCondition 在线工具统一过滤条件（join tools 时拼在 WHERE 中）
const OnlineToolCondition = "tools.status = 1 AND tools.is_online = 1 AND tools.deleted_at IS NULL"

// GetArticleRelatedTools 文章 → 在线工具（文章详情 related_tools）。
// 排序：article_tool_relation.score DESC, article_tool_relation.tool_id ASC；limit > 0 时最多返回 limit 条。
// 恒返回非 nil 切片（无数据/被过滤时为 []）。
func GetArticleRelatedTools(articleID uint, limit int) ([]models.ArticleRelatedTool, error) {
	out := make([]models.ArticleRelatedTool, 0)
	q := database.GetDB().Table("article_tool_relation").
		Select("tools.id, tools.name, tools.slug, "+
			"COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description").
		Joins("JOIN tools ON tools.id = article_tool_relation.tool_id").
		Where("article_tool_relation.article_id = ?", articleID).
		Where(OnlineToolCondition).
		Order("article_tool_relation.score DESC, article_tool_relation.tool_id ASC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	if out == nil {
		out = make([]models.ArticleRelatedTool, 0)
	}
	return out, nil
}

// GetProfessionToolCards 职业 → 在线工具卡（职业详情 transition_advice.recommended_tool_cards）。
// 排序：profession_tool_relation.sort_order ASC, profession_tool_relation.tool_id ASC。
// recommended_tools（slug 数组）同样由本函数结果派生（见 profession_repository.fillProfessionData）。
// 恒返回非 nil 切片。
func GetProfessionToolCards(professionID uint) ([]models.ProfessionToolCard, error) {
	out := make([]models.ProfessionToolCard, 0)
	err := database.GetDB().Table("profession_tool_relation").
		Select("tools.slug, tools.name, "+
			"COALESCE(tools.icon, '') AS icon, "+
			"COALESCE(tools.pricing_model, '') AS pricing_model, "+
			"profession_tool_relation.reason").
		Joins("JOIN tools ON tools.id = profession_tool_relation.tool_id").
		Where("profession_tool_relation.profession_id = ?", professionID).
		Where(OnlineToolCondition).
		Order("profession_tool_relation.sort_order ASC, profession_tool_relation.tool_id ASC").
		Find(&out).Error
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = make([]models.ProfessionToolCard, 0)
	}
	return out, nil
}

// GetPathTools 学习路径/章节 → 在线工具（单组：chapterID=0 为路径级哨兵，否则为某章节）。
// 排序：path_tool_relation.sort_order ASC, path_tool_relation.tool_id ASC。恒返回非 nil 切片。
func GetPathTools(pathID, chapterID uint) ([]models.PathTool, error) {
	out := make([]models.PathTool, 0)
	err := database.GetDB().Table("path_tool_relation").
		Select("tools.id, tools.name, tools.slug, "+
			"COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description, "+
			"path_tool_relation.note, path_tool_relation.sort_order").
		Joins("JOIN tools ON tools.id = path_tool_relation.tool_id").
		Where("path_tool_relation.path_id = ? AND path_tool_relation.chapter_id = ?", pathID, chapterID).
		Where(OnlineToolCondition).
		Order("path_tool_relation.sort_order ASC, path_tool_relation.tool_id ASC").
		Find(&out).Error
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = make([]models.PathTool, 0)
	}
	return out, nil
}

// GetPathToolsBatch 一次取同一路径下多个 chapter_id（可含 0 路径级哨兵）的在线工具，
// 供路径详情 / 章节列表避免 N+1。返回 map[chapterID][]models.PathTool：
// 请求的每个 chapterID 都有条目且为 []（非 nil）；排序 sort_order ASC, tool_id ASC。
func GetPathToolsBatch(pathID uint, chapterIDs []uint) (map[uint][]models.PathTool, error) {
	result := make(map[uint][]models.PathTool, len(chapterIDs))
	for _, chapterID := range chapterIDs {
		result[chapterID] = make([]models.PathTool, 0)
	}
	if len(chapterIDs) == 0 {
		return result, nil
	}

	type pathToolRow struct {
		ChapterID   uint   `gorm:"column:chapter_id"`
		ID          uint   `gorm:"column:id"`
		Name        string `gorm:"column:name"`
		Slug        string `gorm:"column:slug"`
		Icon        string `gorm:"column:icon"`
		Description string `gorm:"column:description"`
		Note        string `gorm:"column:note"`
		SortOrder   int    `gorm:"column:sort_order"`
	}
	var rows []pathToolRow
	err := database.GetDB().Table("path_tool_relation").
		Select("path_tool_relation.chapter_id, tools.id, tools.name, tools.slug, "+
			"COALESCE(tools.icon, '') AS icon, COALESCE(tools.description, '') AS description, "+
			"path_tool_relation.note, path_tool_relation.sort_order").
		Joins("JOIN tools ON tools.id = path_tool_relation.tool_id").
		Where("path_tool_relation.path_id = ?", pathID).
		Where("path_tool_relation.chapter_id IN ?", chapterIDs).
		Where(OnlineToolCondition).
		Order("path_tool_relation.chapter_id ASC, path_tool_relation.sort_order ASC, path_tool_relation.tool_id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ChapterID] = append(result[row.ChapterID], models.PathTool{
			ID:          row.ID,
			Name:        row.Name,
			Slug:        row.Slug,
			Icon:        row.Icon,
			Description: row.Description,
			Note:        row.Note,
			SortOrder:   row.SortOrder,
		})
	}
	return result, nil
}
