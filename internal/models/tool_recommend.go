package models

// ToolRecommendProfession GET /api/tools/recommend 的 data.profession 对象
// （未匹配 / 登录无主职业 / 匿名无参时 data.profession 为 null）。
type ToolRecommendProfession struct {
	ID        uint   `json:"id"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	RiskLevel string `json:"risk_level"`
	RiskScore int    `json:"risk_score"`
}

// ToolRecommendItem GET /api/tools/recommend 的 list[] 元素（契约定稿 §5；不含 profession_chips）。
// scene_label / reason / sort_order 来自 profession_tool_relation；
// IsFavorited 仅登录请求返回（*bool + omitempty：匿名 nil → JSON 不含该键）。
type ToolRecommendItem struct {
	ID           uint     `json:"id"`
	Name         string   `json:"name"`
	Slug         string   `json:"slug"`
	Icon         string   `json:"icon"`
	Description  string   `json:"description"`
	CategoryID   uint     `json:"category_id"`
	CategoryName string   `json:"category_name"`
	Difficulty   string   `json:"difficulty"`
	PricingModel string   `json:"pricing_model"`
	UseCases     []string `json:"use_cases"`
	Tags         []string `json:"tags"`
	TagSlugs     []string `json:"tag_slugs"`
	Rating       float64  `json:"rating"`
	ReviewCount  int      `json:"review_count"`
	ViewCount    int      `json:"view_count"`
	HotRank      int      `json:"hot_rank"`
	Aliases      []string `json:"aliases"`
	Featured     bool     `json:"featured"`
	IsOnline     bool     `json:"is_online"`
	SceneLabel   string   `json:"scene_label"`
	Reason       string   `json:"reason"`
	SortOrder    int      `json:"sort_order"`
	IsFavorited  *bool    `json:"is_favorited,omitempty"`
}
