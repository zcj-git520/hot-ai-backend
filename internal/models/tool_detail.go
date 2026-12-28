package models

import "time"

// 工具详情（GET /api/tools/:slug、GET /api/tools/id/:id）关联区块元素。
// 字段与 PRD v1.5 §5.1–§5.3 / §7.2、contract-answers-frontend.md 对齐；所有 related_* 区块恒存在，空则为 []。

// ToolRelatedProfession 详情 related_professions 元素（全量适用职业，带风险等级；professions.status=1）。
type ToolRelatedProfession struct {
	ID         uint   `json:"id"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	RiskLevel  string `json:"risk_level"`
	RiskScore  int    `json:"risk_score"`
	SceneLabel string `json:"scene_label"`
	Reason     string `json:"reason"`
}

// ToolRelatedArticle 详情 related_articles 元素（最新 5 篇已发布文章）。
type ToolRelatedArticle struct {
	ID          uint      `json:"id"`
	Title       string    `json:"title"`
	SourceName  string    `json:"source_name"`
	PublishedAt time.Time `json:"published_at"`
}

// ToolRelatedPath 详情 related_paths 元素（path_tool_relation.chapter_id=0：整条路径会用到的工具）。
type ToolRelatedPath struct {
	ID    uint   `json:"id"`
	Title string `json:"title"`
	Slug  string `json:"slug"`
	Note  string `json:"note"`
}

// ToolRelatedChapter 详情 related_chapters 元素（path_tool_relation.chapter_id<>0：章节推荐工具）。
type ToolRelatedChapter struct {
	ID         uint   `json:"id"`
	PathID     uint   `json:"path_id"`
	PathTitle  string `json:"path_title"`
	Title      string `json:"title"`
	OrderIndex int    `json:"order_index"`
	Note       string `json:"note"`
}

// ToolRelatedTool 详情 related_tools 元素（只读 tool_relations，无同分类回退）。
type ToolRelatedTool struct {
	ID           uint   `json:"id"`
	Name         string `json:"name"`
	Slug         string `json:"slug"`
	Icon         string `json:"icon"`
	Description  string `json:"description"`
	PricingModel string `json:"pricing_model"`
	RelationType string `json:"relation_type"`
	Note         string `json:"note"`
}
