package models

// 公共关联读接口的工具视图（T9/T11/T12 共用形状；字段与 contract-answers-frontend.md / PRD v1.5 对齐）。

// ArticleRelatedTool 文章详情 related_tools 元素（GET /api/articles/:id）
type ArticleRelatedTool struct {
	ID          uint   `gorm:"column:id" json:"id"`
	Name        string `gorm:"column:name" json:"name"`
	Slug        string `gorm:"column:slug" json:"slug"`
	Icon        string `gorm:"column:icon" json:"icon"`
	Description string `gorm:"column:description" json:"description"`
}

// ProfessionToolCard 职业详情 transition_advice.recommended_tool_cards 元素（GET /api/professions/:id）
type ProfessionToolCard struct {
	Slug         string `gorm:"column:slug" json:"slug"`
	Name         string `gorm:"column:name" json:"name"`
	Icon         string `gorm:"column:icon" json:"icon"`
	PricingModel string `gorm:"column:pricing_model" json:"pricing_model"`
	Reason       string `gorm:"column:reason" json:"reason"`
}

// PathTool 学习路径/章节 tools 元素（路径详情根 tools、chapters_view[].tools、章节列表/详情的 tools）
type PathTool struct {
	ID          uint   `gorm:"column:id" json:"id"`
	Name        string `gorm:"column:name" json:"name"`
	Slug        string `gorm:"column:slug" json:"slug"`
	Icon        string `gorm:"column:icon" json:"icon"`
	Description string `gorm:"column:description" json:"description"`
	Note        string `gorm:"column:note" json:"note"`
	SortOrder   int    `gorm:"column:sort_order" json:"sort_order"`
}
