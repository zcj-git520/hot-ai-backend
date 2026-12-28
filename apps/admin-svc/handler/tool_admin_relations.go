package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
	"gorm.io/gorm"
)

// T14 关联编辑（contract-answers-frontend.md §14f / 附录 B.6）：
//   - GET  /api/admin/tools/:id/relations           4 类关联（带展示名便利键）
//   - PUT  /api/admin/tools/:id/relations           4 个键各自整体替换（出现即替换 / 未出现不动 / [] 清空）
//   - POST /api/admin/tools/:id/articles/:article_id/confirm   AI 关联确认（ai → manual，幂等）

func relationsError(format string, args ...interface{}) error {
	return types.NewBadRequestError("invalid relations: " + fmt.Sprintf(format, args...))
}

// ---------------------------------------------------------------------------
// GET 响应 / GORM 扫描结构
// ---------------------------------------------------------------------------

type adminRelationProfession struct {
	ProfessionID   uint   `gorm:"column:profession_id" json:"profession_id"`
	ProfessionName string `gorm:"column:profession_name" json:"profession_name"`
	SceneLabel     string `gorm:"column:scene_label" json:"scene_label"`
	Reason         string `gorm:"column:reason" json:"reason"`
	SortOrder      int    `gorm:"column:sort_order" json:"sort_order"`
}

type adminRelationArticle struct {
	ArticleID uint      `gorm:"column:article_id" json:"article_id"`
	Title     string    `gorm:"column:title" json:"title"`
	Source    string    `gorm:"column:source" json:"source"`
	Score     float64   `gorm:"column:score" json:"score"`
	CreatedAt time.Time `gorm:"column:created_at" json:"created_at"`
}

type adminRelationPath struct {
	PathID       uint   `gorm:"column:path_id" json:"path_id"`
	PathTitle    string `gorm:"column:path_title" json:"path_title"`
	ChapterID    int    `gorm:"column:chapter_id" json:"chapter_id"`
	ChapterTitle string `gorm:"column:chapter_title" json:"chapter_title"`
	Note         string `gorm:"column:note" json:"note"`
	SortOrder    int    `gorm:"column:sort_order" json:"sort_order"`
}

type adminRelationTool struct {
	RelatedToolID uint   `gorm:"column:related_tool_id" json:"related_tool_id"`
	Name          string `gorm:"column:name" json:"name"`
	Slug          string `gorm:"column:slug" json:"slug"`
	Icon          string `gorm:"column:icon" json:"icon"`
	RelationType  string `gorm:"column:relation_type" json:"relation_type"`
	Note          string `gorm:"column:note" json:"note"`
	SortOrder     int    `gorm:"column:sort_order" json:"sort_order"`
}

// GET /api/admin/tools/:id/relations
func (h *AdminToolHandler) GetToolRelations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := parsePathUint(r, "id")
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	db := database.GetDB()
	exists, err := toolExists(db, id)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if !exists {
		httpx.ErrorCtx(ctx, w, types.NewNotFoundError(toolNotFoundMessage))
		return
	}

	professions := make([]adminRelationProfession, 0)
	if err := db.Table("profession_tool_relation").
		Select("profession_tool_relation.profession_id, "+
			"COALESCE(professions.name, '') AS profession_name, "+
			"COALESCE(profession_tool_relation.scene_label, '') AS scene_label, "+
			"COALESCE(profession_tool_relation.reason, '') AS reason, "+
			"profession_tool_relation.sort_order").
		Joins("LEFT JOIN professions ON professions.id = profession_tool_relation.profession_id").
		Where("profession_tool_relation.tool_id = ?", id).
		Order("profession_tool_relation.sort_order ASC, profession_tool_relation.id ASC").
		Find(&professions).Error; err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if professions == nil {
		professions = []adminRelationProfession{}
	}

	articles := make([]adminRelationArticle, 0)
	if err := db.Table("article_tool_relation").
		Select("article_tool_relation.article_id, "+
			"COALESCE(articles.title, '') AS title, "+
			"article_tool_relation.source, article_tool_relation.score, article_tool_relation.created_at").
		Joins("LEFT JOIN articles ON articles.id = article_tool_relation.article_id").
		Where("article_tool_relation.tool_id = ?", id).
		Order("article_tool_relation.created_at DESC, article_tool_relation.id DESC").
		Find(&articles).Error; err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if articles == nil {
		articles = []adminRelationArticle{}
	}

	paths := make([]adminRelationPath, 0)
	if err := db.Table("path_tool_relation").
		Select("path_tool_relation.path_id, "+
			"COALESCE(learning_paths.title, '') AS path_title, "+
			"path_tool_relation.chapter_id, "+
			"COALESCE(path_chapters.title, '') AS chapter_title, "+
			"COALESCE(path_tool_relation.note, '') AS note, "+
			"path_tool_relation.sort_order").
		Joins("LEFT JOIN learning_paths ON learning_paths.id = path_tool_relation.path_id").
		Joins("LEFT JOIN path_chapters ON path_chapters.id = path_tool_relation.chapter_id AND path_chapters.path_id = path_tool_relation.path_id").
		Where("path_tool_relation.tool_id = ?", id).
		Order("path_tool_relation.path_id ASC, path_tool_relation.chapter_id ASC, path_tool_relation.sort_order ASC, path_tool_relation.id ASC").
		Find(&paths).Error; err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if paths == nil {
		paths = []adminRelationPath{}
	}

	relatedTools := make([]adminRelationTool, 0)
	if err := db.Table("tool_relations").
		Select("tool_relations.related_tool_id, "+
			"COALESCE(tools.name, '') AS name, "+
			"COALESCE(tools.slug, '') AS slug, "+
			"COALESCE(tools.icon, '') AS icon, "+
			"tool_relations.relation_type, "+
			"COALESCE(tool_relations.note, '') AS note, "+
			"tool_relations.sort_order").
		Joins("LEFT JOIN tools ON tools.id = tool_relations.related_tool_id").
		Where("tool_relations.tool_id = ?", id).
		Order("tool_relations.sort_order ASC, tool_relations.id ASC").
		Find(&relatedTools).Error; err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if relatedTools == nil {
		relatedTools = []adminRelationTool{}
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"professions":   professions,
		"articles":      articles,
		"paths":         paths,
		"related_tools": relatedTools,
	}))
}

// ---------------------------------------------------------------------------
// PUT /api/admin/tools/:id/relations
// ---------------------------------------------------------------------------

type relProfessionInput struct {
	ProfessionID uint   `json:"profession_id"`
	SceneLabel   string `json:"scene_label"`
	Reason       string `json:"reason"`
	SortOrder    int    `json:"sort_order"`
}

type relArticleInput struct {
	ArticleID uint     `json:"article_id"`
	Source    *string  `json:"source"`
	Score     *float64 `json:"score"`
}

type relPathInput struct {
	PathID    uint   `json:"path_id"`
	ChapterID int    `json:"chapter_id"`
	Note      string `json:"note"`
	SortOrder int    `json:"sort_order"`
}

type relToolInput struct {
	RelatedToolID uint   `json:"related_tool_id"`
	RelationType  string `json:"relation_type"`
	Note          string `json:"note"`
	SortOrder     int    `json:"sort_order"`
}

type professionRelationInsert struct {
	ProfessionID uint   `gorm:"column:profession_id"`
	ToolID       uint   `gorm:"column:tool_id"`
	SceneLabel   string `gorm:"column:scene_label"`
	Reason       string `gorm:"column:reason"`
	SortOrder    int    `gorm:"column:sort_order"`
}

type articleRelationInsert struct {
	ArticleID uint      `gorm:"column:article_id"`
	ToolID    uint      `gorm:"column:tool_id"`
	Source    string    `gorm:"column:source"`
	Score     float64   `gorm:"column:score"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

type pathRelationInsert struct {
	PathID    uint   `gorm:"column:path_id"`
	ChapterID int    `gorm:"column:chapter_id"`
	ToolID    uint   `gorm:"column:tool_id"`
	Note      string `gorm:"column:note"`
	SortOrder int    `gorm:"column:sort_order"`
}

type toolRelationInsert struct {
	ToolID        uint   `gorm:"column:tool_id"`
	RelatedToolID uint   `gorm:"column:related_tool_id"`
	RelationType  string `gorm:"column:relation_type"`
	Note          string `gorm:"column:note"`
	SortOrder     int    `gorm:"column:sort_order"`
}

func decodeRelationsArray(raw json.RawMessage, key string, dst interface{}) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return relationsError("invalid %s payload", key)
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return relationsError("invalid %s payload", key)
	}
	return nil
}

// UpdateToolRelations 整体保存关联：四个键各自整体替换（出现即替换、未出现保持不变、[] 清空），
// 整单事务、先校验后写；校验失败 400 且不落库。
func (h *AdminToolHandler) UpdateToolRelations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := parsePathUint(r, "id")
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		httpx.ErrorCtx(ctx, w, relationsError("invalid request body"))
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		httpx.ErrorCtx(ctx, w, relationsError("invalid request body"))
		return
	}

	db := database.GetDB()
	exists, err := toolExists(db, id)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if !exists {
		httpx.ErrorCtx(ctx, w, types.NewNotFoundError(toolNotFoundMessage))
		return
	}

	var (
		professions  []relProfessionInput
		articles     []relArticleInput
		paths        []relPathInput
		relatedTools []relToolInput
		profSet      bool
		artSet       bool
		pathSet      bool
		toolSet      bool
	)
	if raw, ok := fields["professions"]; ok {
		profSet = true
		if err := decodeRelationsArray(raw, "professions", &professions); err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}
	if raw, ok := fields["articles"]; ok {
		artSet = true
		if err := decodeRelationsArray(raw, "articles", &articles); err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}
	if raw, ok := fields["paths"]; ok {
		pathSet = true
		if err := decodeRelationsArray(raw, "paths", &paths); err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}
	if raw, ok := fields["related_tools"]; ok {
		toolSet = true
		if err := decodeRelationsArray(raw, "related_tools", &relatedTools); err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}

	// ---- 先校验（全部通过后才进入事务写入）----
	if profSet {
		if err := validateProfessionRelations(db, professions); err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}
	if artSet {
		if err := validateArticleRelations(db, articles); err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}
	if pathSet {
		if err := validatePathRelations(db, paths); err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}
	if toolSet {
		if err := validateRelatedToolRelations(db, id, relatedTools); err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}

	// ---- 事务写入 ----
	err = db.Transaction(func(tx *gorm.DB) error {
		if profSet {
			if err := tx.Exec("DELETE FROM profession_tool_relation WHERE tool_id = ?", id).Error; err != nil {
				return err
			}
			if len(professions) > 0 {
				rows := make([]professionRelationInsert, 0, len(professions))
				for _, it := range professions {
					rows = append(rows, professionRelationInsert{
						ProfessionID: it.ProfessionID,
						ToolID:       id,
						SceneLabel:   it.SceneLabel,
						Reason:       it.Reason,
						SortOrder:    it.SortOrder,
					})
				}
				if err := tx.Table("profession_tool_relation").Create(&rows).Error; err != nil {
					return err
				}
			}
		}

		if artSet {
			if err := tx.Exec("DELETE FROM article_tool_relation WHERE tool_id = ?", id).Error; err != nil {
				return err
			}
			if len(articles) > 0 {
				now := time.Now()
				rows := make([]articleRelationInsert, 0, len(articles))
				for _, it := range articles {
					rows = append(rows, articleRelationInsert{
						ArticleID: it.ArticleID,
						ToolID:    id,
						Source:    *it.Source,
						Score:     *it.Score,
						CreatedAt: now,
					})
				}
				if err := tx.Table("article_tool_relation").Create(&rows).Error; err != nil {
					return err
				}
			}
		}

		if pathSet {
			if err := tx.Exec("DELETE FROM path_tool_relation WHERE tool_id = ?", id).Error; err != nil {
				return err
			}
			if len(paths) > 0 {
				rows := make([]pathRelationInsert, 0, len(paths))
				for _, it := range paths {
					rows = append(rows, pathRelationInsert{
						PathID:    it.PathID,
						ChapterID: it.ChapterID,
						ToolID:    id,
						Note:      it.Note,
						SortOrder: it.SortOrder,
					})
				}
				if err := tx.Table("path_tool_relation").Create(&rows).Error; err != nil {
					return err
				}
			}
		}

		if toolSet {
			// 双向：先删 tool_id=:id 与 related_tool_id=:id 的行（含别家指向本工具的反向行），
			// 再写入请求对（A→B）+ 反向行（B→A），按 (a,b) 去重。
			if err := tx.Exec("DELETE FROM tool_relations WHERE tool_id = ? OR related_tool_id = ?", id, id).Error; err != nil {
				return err
			}
			if len(relatedTools) > 0 {
				rows := make([]toolRelationInsert, 0, len(relatedTools)*2)
				seen := make(map[[2]uint]bool, len(relatedTools)*2)
				add := func(a, b uint, relationType, note string, sortOrder int) {
					key := [2]uint{a, b}
					if seen[key] {
						return
					}
					seen[key] = true
					rows = append(rows, toolRelationInsert{
						ToolID:        a,
						RelatedToolID: b,
						RelationType:  relationType,
						Note:          note,
						SortOrder:     sortOrder,
					})
				}
				for _, it := range relatedTools {
					add(id, it.RelatedToolID, it.RelationType, it.Note, it.SortOrder)
					add(it.RelatedToolID, id, it.RelationType, it.Note, it.SortOrder)
				}
				if err := tx.Table("tool_relations").Create(&rows).Error; err != nil {
					return err
				}
			}
		}

		return nil
	})
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{"success": true}))
}

// ---------------------------------------------------------------------------
// 关联校验（全部在执行写入前完成）
// ---------------------------------------------------------------------------

func validateProfessionRelations(db *gorm.DB, items []relProfessionInput) error {
	seen := make(map[uint]bool, len(items))
	ids := make([]uint, 0, len(items))
	for _, it := range items {
		if it.ProfessionID == 0 {
			return relationsError("invalid profession_id")
		}
		if seen[it.ProfessionID] {
			return relationsError("duplicate profession_id %d", it.ProfessionID)
		}
		seen[it.ProfessionID] = true
		ids = append(ids, it.ProfessionID)
	}
	if len(ids) == 0 {
		return nil
	}
	var found []uint
	if err := db.Table("professions").Where("id IN ?", ids).Pluck("id", &found).Error; err != nil {
		return err
	}
	if len(found) != len(ids) {
		return relationsError("profession not found")
	}
	return nil
}

func validateArticleRelations(db *gorm.DB, items []relArticleInput) error {
	seen := make(map[uint]bool, len(items))
	ids := make([]uint, 0, len(items))
	for i := range items {
		it := &items[i]
		if it.ArticleID == 0 {
			return relationsError("invalid article_id")
		}
		if seen[it.ArticleID] {
			return relationsError("duplicate article_id %d", it.ArticleID)
		}
		seen[it.ArticleID] = true
		ids = append(ids, it.ArticleID)

		if it.Source == nil {
			s := "manual"
			it.Source = &s
		} else if *it.Source != "ai" && *it.Source != "manual" {
			return relationsError("invalid source value")
		}
		if it.Score == nil {
			v := 1.0
			it.Score = &v
		} else if *it.Score < 0 || *it.Score > 1 {
			return relationsError("invalid score value")
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var found []uint
	if err := db.Table("articles").Where("id IN ?", ids).Pluck("id", &found).Error; err != nil {
		return err
	}
	if len(found) != len(ids) {
		return relationsError("article not found")
	}
	return nil
}

func validatePathRelations(db *gorm.DB, items []relPathInput) error {
	type pathChapterKey struct {
		pathID    uint
		chapterID int
	}
	seen := make(map[pathChapterKey]bool, len(items))
	pathSeen := make(map[uint]bool, len(items))
	pathIDs := make([]uint, 0, len(items))
	chapterIDs := make([]uint, 0, len(items))
	for _, it := range items {
		if it.PathID == 0 {
			return relationsError("invalid path_id")
		}
		if it.ChapterID < 0 {
			return relationsError("invalid chapter_id")
		}
		key := pathChapterKey{pathID: it.PathID, chapterID: it.ChapterID}
		if seen[key] {
			return relationsError("duplicate path/chapter %d/%d", it.PathID, it.ChapterID)
		}
		seen[key] = true
		if !pathSeen[it.PathID] {
			pathSeen[it.PathID] = true
			pathIDs = append(pathIDs, it.PathID)
		}
		if it.ChapterID != 0 {
			chapterIDs = append(chapterIDs, uint(it.ChapterID))
		}
	}
	if len(pathIDs) == 0 {
		return nil
	}
	var foundPaths []uint
	if err := db.Table("learning_paths").Where("id IN ?", pathIDs).Pluck("id", &foundPaths).Error; err != nil {
		return err
	}
	if len(foundPaths) != len(pathIDs) {
		return relationsError("path not found")
	}
	if len(chapterIDs) == 0 {
		return nil
	}
	type chapterRow struct {
		ID     uint `gorm:"column:id"`
		PathID uint `gorm:"column:path_id"`
	}
	var chapters []chapterRow
	if err := db.Table("path_chapters").Select("id, path_id").Where("id IN ?", chapterIDs).Find(&chapters).Error; err != nil {
		return err
	}
	chapterPath := make(map[uint]uint, len(chapters))
	for _, ch := range chapters {
		chapterPath[ch.ID] = ch.PathID
	}
	for _, it := range items {
		if it.ChapterID == 0 {
			continue // 0 = 路径级哨兵，无需章节校验
		}
		pid, ok := chapterPath[uint(it.ChapterID)]
		if !ok || pid != it.PathID {
			return relationsError("chapter does not belong to path")
		}
	}
	return nil
}

func validateRelatedToolRelations(db *gorm.DB, toolID uint, items []relToolInput) error {
	seen := make(map[uint]bool, len(items))
	ids := make([]uint, 0, len(items))
	for _, it := range items {
		if it.RelatedToolID == 0 {
			return relationsError("invalid related_tool_id")
		}
		if it.RelatedToolID == toolID {
			return relationsError("related_tool_id cannot be the tool itself")
		}
		if seen[it.RelatedToolID] {
			return relationsError("duplicate related_tool_id %d", it.RelatedToolID)
		}
		seen[it.RelatedToolID] = true
		if !containsString(toolRelationTypeValues, it.RelationType) {
			return relationsError("invalid relation_type value")
		}
		ids = append(ids, it.RelatedToolID)
	}
	if len(ids) == 0 {
		return nil
	}
	var found []uint
	if err := db.Table("tools").Where("id IN ? AND deleted_at IS NULL", ids).Pluck("id", &found).Error; err != nil {
		return err
	}
	if len(found) != len(ids) {
		return relationsError("related tool not found")
	}
	return nil
}

// ---------------------------------------------------------------------------
// POST /api/admin/tools/:id/articles/:article_id/confirm
// ---------------------------------------------------------------------------

// ConfirmArticleRelation AI 关联确认：article_tool_relation.source ai → manual（已是 manual 幂等 200）；
// 关联行不存在 → 404 relation not found。
func (h *AdminToolHandler) ConfirmArticleRelation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	toolID, err := parsePathUint(r, "id")
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	articleID, err := parsePathUint(r, "article_id")
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	db := database.GetDB()
	type relRow struct {
		ID     uint   `gorm:"column:id"`
		Source string `gorm:"column:source"`
	}
	var rows []relRow
	if err := db.Table("article_tool_relation").
		Select("id, source").
		Where("tool_id = ? AND article_id = ?", toolID, articleID).
		Limit(1).
		Find(&rows).Error; err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if len(rows) == 0 {
		httpx.ErrorCtx(ctx, w, types.NewNotFoundError("relation not found"))
		return
	}

	if rows[0].Source != "manual" {
		if err := db.Table("article_tool_relation").
			Where("id = ?", rows[0].ID).
			Update("source", "manual").Error; err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{"success": true}))
}
