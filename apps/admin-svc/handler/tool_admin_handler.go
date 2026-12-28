package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/types"

	"github.com/go-sql-driver/mysql"
	"github.com/zeromicro/go-zero/rest/httpx"
	"gorm.io/gorm"
)

// AdminToolHandler 管理后台工具管理（T14）：
// 工具 CRUD（GET/POST/PUT/DELETE）+ 关联编辑（GET/PUT relations）+ AI 关联确认（confirm）。
//
// 口径见 contract-answers-frontend.md §14a–f 与附录 B：
//   - 列表/详情项 = 完整 admin tool 对象（tags=标签名数组、tag_slugs=等长 slug 数组、无 popularity）；
//   - 错误统一走 types.SetupErrorHandler 的 JSON：400 invalid <field> value / 404 tool not found /
//     409 slug exists / 500 internal server error。
type AdminToolHandler struct {
	reviewRepo *repository.ToolReviewRepository
}

// NewAdminToolHandler 创建工具管理处理器实例
func NewAdminToolHandler() *AdminToolHandler {
	return &AdminToolHandler{
		reviewRepo: repository.NewToolReviewRepository(),
	}
}

var (
	toolDifficultyValues   = []string{"beginner", "intermediate", "advanced"}
	toolPricingModelValues = []string{"free", "freemium", "paid", "opensource"}
	toolReviewStatusValues = []string{"pending", "approved", "rejected", "revision_requested"}
	toolRelationTypeValues = []string{"alternative", "complement", "related"}
)

const toolNotFoundMessage = "tool not found"
const slugExistsMessage = "slug exists"

// adminActor 取操作管理员（X-Admin-ID，缺省 "system"；鉴权按 owner 决定本期不做）
func adminActor(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("X-Admin-ID")); v != "" {
		return v
	}
	return "system"
}

func newConflictError(message string) error {
	return &types.APIError{Code: http.StatusConflict, Message: message}
}

// isUniqueViolation MySQL 唯一键冲突（1062）
func isUniqueViolation(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// parsePathUint 解析路径参数中的正整数 ID；非法返回 400 invalid <name> value。
func parsePathUint(r *http.Request, name string) (uint, error) {
	raw := strings.TrimSpace(getPathValue(r, name))
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || v == 0 {
		return 0, types.NewInvalidParamError(name)
	}
	return uint(v), nil
}

// ---------------------------------------------------------------------------
// admin tool 视图（附录 B.2）
// ---------------------------------------------------------------------------

// adminToolSelectColumns 显式列出 tools 的列（不选旧 tools.tags / popularity）。
const adminToolSelectColumns = "tools.id, tools.name, tools.slug, " +
	"COALESCE(tools.icon, '') AS icon, " +
	"COALESCE(tools.description, '') AS description, " +
	"COALESCE(tools.official_url, '') AS official_url, " +
	"COALESCE(tools.documentation_url, '') AS documentation_url, " +
	"tools.pricing AS pricing, " +
	"COALESCE(tools.pricing_description, '') AS pricing_description, " +
	"tools.category_id, " +
	"COALESCE(tool_categories.name, '') AS category_name, " +
	"COALESCE(tools.difficulty, '') AS difficulty, " +
	"COALESCE(tools.pricing_model, '') AS pricing_model, " +
	"tools.use_cases AS use_cases, " +
	"tools.aliases AS aliases, " +
	"tools.hot_rank, " +
	"COALESCE(tools.rating, 0) AS rating, " +
	"tools.review_count, tools.view_count, tools.featured, tools.status, tools.is_online, " +
	"tools.external_id, tools.created_by, tools.updated_by, tools.created_at, tools.updated_at, tools.deleted_at, " +
	"COALESCE(tools.review_status, '') AS review_status, " +
	"tools.submitted_at, " +
	"COALESCE(tools.submitted_by, '') AS submitted_by, " +
	"COALESCE(tools.revision_reason, '') AS revision_reason, " +
	"tools.access_level"

type adminToolRow struct {
	ID                 uint       `gorm:"column:id"`
	Name               string     `gorm:"column:name"`
	Slug               string     `gorm:"column:slug"`
	Icon               string     `gorm:"column:icon"`
	Description        string     `gorm:"column:description"`
	OfficialURL        string     `gorm:"column:official_url"`
	DocumentationURL   string     `gorm:"column:documentation_url"`
	Pricing            *string    `gorm:"column:pricing"`
	PricingDescription string     `gorm:"column:pricing_description"`
	CategoryID         uint       `gorm:"column:category_id"`
	CategoryName       string     `gorm:"column:category_name"`
	Difficulty         string     `gorm:"column:difficulty"`
	PricingModel       string     `gorm:"column:pricing_model"`
	UseCases           *string    `gorm:"column:use_cases"`
	Aliases            *string    `gorm:"column:aliases"`
	HotRank            int        `gorm:"column:hot_rank"`
	Rating             float64    `gorm:"column:rating"`
	ReviewCount        int        `gorm:"column:review_count"`
	ViewCount          int        `gorm:"column:view_count"`
	Featured           bool       `gorm:"column:featured"`
	Status             int8       `gorm:"column:status"`
	IsOnline           bool       `gorm:"column:is_online"`
	ExternalID         *string    `gorm:"column:external_id"`
	CreatedBy          *string    `gorm:"column:created_by"`
	UpdatedBy          *string    `gorm:"column:updated_by"`
	CreatedAt          time.Time  `gorm:"column:created_at"`
	UpdatedAt          time.Time  `gorm:"column:updated_at"`
	DeletedAt          *time.Time `gorm:"column:deleted_at"`
	ReviewStatus       string     `gorm:"column:review_status"`
	SubmittedAt        *time.Time `gorm:"column:submitted_at"`
	SubmittedBy        string     `gorm:"column:submitted_by"`
	RevisionReason     string     `gorm:"column:revision_reason"`
	AccessLevel        int        `gorm:"column:access_level"`
}

// adminToolView admin 工具对象（JSON 字段 = 附录 B.2，无 popularity）
type adminToolView struct {
	ID                 uint       `json:"id"`
	Name               string     `json:"name"`
	Slug               string     `json:"slug"`
	Icon               string     `json:"icon"`
	Description        string     `json:"description"`
	OfficialURL        string     `json:"official_url"`
	DocumentationURL   string     `json:"documentation_url"`
	Pricing            string     `json:"pricing"`
	PricingDescription string     `json:"pricing_description"`
	CategoryID         uint       `json:"category_id"`
	CategoryName       string     `json:"category_name"`
	Difficulty         string     `json:"difficulty"`
	PricingModel       string     `json:"pricing_model"`
	UseCases           []string   `json:"use_cases"`
	Aliases            []string   `json:"aliases"`
	Tags               []string   `json:"tags"`
	TagSlugs           []string   `json:"tag_slugs"`
	HotRank            int        `json:"hot_rank"`
	Rating             float64    `json:"rating"`
	ReviewCount        int        `json:"review_count"`
	ViewCount          int        `json:"view_count"`
	Featured           bool       `json:"featured"`
	Status             int8       `json:"status"`
	IsOnline           bool       `json:"is_online"`
	ExternalID         *string    `json:"external_id"`
	CreatedBy          *string    `json:"created_by"`
	UpdatedBy          *string    `json:"updated_by"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	DeletedAt          *time.Time `json:"deleted_at"`
	ReviewStatus       string     `json:"review_status"`
	SubmittedAt        *time.Time `json:"submitted_at"`
	SubmittedBy        string     `json:"submitted_by"`
	RevisionReason     string     `json:"revision_reason"`
	AccessLevel        int        `json:"access_level"`
}

func parseJSONStringList(raw *string) []string {
	out := []string{}
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return out
	}
	var list []string
	if err := json.Unmarshal([]byte(*raw), &list); err != nil || list == nil {
		return out
	}
	return list
}

func (row adminToolRow) toView(tagNames, tagSlugs []string) adminToolView {
	pricing := ""
	if row.Pricing != nil {
		pricing = *row.Pricing
	}
	if tagNames == nil {
		tagNames = []string{}
	}
	if tagSlugs == nil {
		tagSlugs = []string{}
	}
	return adminToolView{
		ID:                 row.ID,
		Name:               row.Name,
		Slug:               row.Slug,
		Icon:               row.Icon,
		Description:        row.Description,
		OfficialURL:        row.OfficialURL,
		DocumentationURL:   row.DocumentationURL,
		Pricing:            pricing,
		PricingDescription: row.PricingDescription,
		CategoryID:         row.CategoryID,
		CategoryName:       row.CategoryName,
		Difficulty:         row.Difficulty,
		PricingModel:       row.PricingModel,
		UseCases:           parseJSONStringList(row.UseCases),
		Aliases:            parseJSONStringList(row.Aliases),
		Tags:               tagNames,
		TagSlugs:           tagSlugs,
		HotRank:            row.HotRank,
		Rating:             row.Rating,
		ReviewCount:        row.ReviewCount,
		ViewCount:          row.ViewCount,
		Featured:           row.Featured,
		Status:             row.Status,
		IsOnline:           row.IsOnline,
		ExternalID:         row.ExternalID,
		CreatedBy:          row.CreatedBy,
		UpdatedBy:          row.UpdatedBy,
		CreatedAt:          row.CreatedAt,
		UpdatedAt:          row.UpdatedAt,
		DeletedAt:          row.DeletedAt,
		ReviewStatus:       row.ReviewStatus,
		SubmittedAt:        row.SubmittedAt,
		SubmittedBy:        row.SubmittedBy,
		RevisionReason:     row.RevisionReason,
		AccessLevel:        row.AccessLevel,
	}
}

// loadAdminToolViews 批量补标签（名称数组 + 等长 slug 数组，按 tool_tags.id 排序）。
func loadAdminToolViews(db *gorm.DB, rows []adminToolRow) ([]adminToolView, error) {
	views := make([]adminToolView, 0, len(rows))
	if len(rows) == 0 {
		return views, nil
	}
	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}

	type tagRelRow struct {
		ToolID uint   `gorm:"column:tool_id"`
		Name   string `gorm:"column:name"`
		Slug   string `gorm:"column:slug"`
	}
	var tagRows []tagRelRow
	if err := db.Table("tool_tag_relations").
		Select("tool_tag_relations.tool_id, tool_tags.name, tool_tags.slug").
		Joins("JOIN tool_tags ON tool_tags.id = tool_tag_relations.tag_id").
		Where("tool_tag_relations.tool_id IN ?", ids).
		Order("tool_tag_relations.tool_id ASC, tool_tags.id ASC").
		Find(&tagRows).Error; err != nil {
		return nil, err
	}
	names := make(map[uint][]string, len(ids))
	slugs := make(map[uint][]string, len(ids))
	for _, tr := range tagRows {
		names[tr.ToolID] = append(names[tr.ToolID], tr.Name)
		slugs[tr.ToolID] = append(slugs[tr.ToolID], tr.Slug)
	}

	for _, row := range rows {
		views = append(views, row.toView(names[row.ID], slugs[row.ID]))
	}
	return views, nil
}

// loadAdminToolView 读取单个未软删工具；不存在返回 (nil, nil)。
func loadAdminToolView(db *gorm.DB, id uint) (*adminToolView, error) {
	var rows []adminToolRow
	if err := db.Table("tools").
		Select(adminToolSelectColumns).
		Joins("LEFT JOIN tool_categories ON tool_categories.id = tools.category_id").
		Where("tools.id = ? AND tools.deleted_at IS NULL", id).
		Limit(1).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	views, err := loadAdminToolViews(db, rows)
	if err != nil {
		return nil, err
	}
	return &views[0], nil
}

// toolExists 工具存在且未被软删。
func toolExists(db *gorm.DB, id uint) (bool, error) {
	var ids []uint
	if err := db.Table("tools").
		Where("id = ? AND deleted_at IS NULL", id).
		Limit(1).
		Pluck("id", &ids).Error; err != nil {
		return false, err
	}
	return len(ids) > 0, nil
}

// ---------------------------------------------------------------------------
// 请求体解析（POST 全量 / PUT 部分更新）
// ---------------------------------------------------------------------------

func readJSONObject(r *http.Request) (map[string]json.RawMessage, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, types.NewBadRequestError("invalid request body")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return nil, types.NewBadRequestError("invalid request body")
	}
	return fields, nil
}

func parseJSONString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", false
	}
	return s, true
}

func parseJSONInt(raw json.RawMessage) (int, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return 0, false
	}
	if trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9') {
		return 0, false
	}
	v, err := strconv.Atoi(string(trimmed))
	if err != nil {
		return 0, false
	}
	return v, true
}

// parseJSONBool 接受 true/false 以及 0/1 数字（is_online 等）。
func parseJSONBool(raw json.RawMessage) (bool, bool) {
	trimmed := bytes.TrimSpace(raw)
	switch string(trimmed) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	if n, ok := parseJSONInt(raw); ok {
		switch n {
		case 0:
			return false, true
		case 1:
			return true, true
		}
	}
	return false, false
}

func parseJSONStringArray(raw json.RawMessage) ([]string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := parseJSONString(item)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// toolWriteInput 解析后的写请求（present 记录请求体出现的键，PUT 只写出现的键）
type toolWriteInput struct {
	present map[string]bool

	Name             string
	Slug             string
	Icon             string
	Description      string
	CategoryID       uint
	Difficulty       string
	PricingModel     *string
	Pricing          *string
	PricingDesc      string
	UseCases         []string
	UseCasesSet      bool
	Aliases          []string
	AliasesSet       bool
	Tags             []string
	TagsSet          bool
	OfficialURL      string
	DocumentationURL string
	HotRank          int
	Status           int8
	Featured         bool
	IsOnline         bool
	AccessLevel      int
}

func parseToolWriteInput(fields map[string]json.RawMessage, isCreate bool) (*toolWriteInput, error) {
	in := &toolWriteInput{
		present:    map[string]bool{},
		Status:     1,
		IsOnline:   true,
		Difficulty: "beginner",
	}

	// name（POST 必填，非空）
	if raw, ok := fields["name"]; ok {
		s, ok := parseJSONString(raw)
		if !ok || strings.TrimSpace(s) == "" {
			return nil, types.NewInvalidParamError("name")
		}
		in.Name, in.present["name"] = s, true
	} else if isCreate {
		return nil, types.NewInvalidParamError("name")
	}

	// slug（POST 必填，非空）
	if raw, ok := fields["slug"]; ok {
		s, ok := parseJSONString(raw)
		if !ok || strings.TrimSpace(s) == "" {
			return nil, types.NewInvalidParamError("slug")
		}
		in.Slug, in.present["slug"] = s, true
	} else if isCreate {
		return nil, types.NewInvalidParamError("slug")
	}

	for _, f := range []struct {
		key string
		dst *string
	}{
		{"icon", &in.Icon},
		{"description", &in.Description},
		{"pricing_description", &in.PricingDesc},
		{"official_url", &in.OfficialURL},
		{"documentation_url", &in.DocumentationURL},
	} {
		if raw, ok := fields[f.key]; ok {
			s, ok := parseJSONString(raw)
			if !ok {
				return nil, types.NewInvalidParamError(f.key)
			}
			*f.dst = s
			in.present[f.key] = true
		}
	}

	if raw, ok := fields["category_id"]; ok {
		v, ok := parseJSONInt(raw)
		if !ok || v < 0 {
			return nil, types.NewInvalidParamError("category_id")
		}
		in.CategoryID, in.present["category_id"] = uint(v), true
	}

	if raw, ok := fields["difficulty"]; ok {
		s, ok := parseJSONString(raw)
		if !ok || !containsString(toolDifficultyValues, s) {
			return nil, types.NewInvalidParamError("difficulty")
		}
		in.Difficulty, in.present["difficulty"] = s, true
	}

	if raw, ok := fields["pricing_model"]; ok {
		s, ok := parseJSONString(raw)
		if !ok || !containsString(toolPricingModelValues, s) {
			return nil, types.NewInvalidParamError("pricing_model")
		}
		in.PricingModel = &s
		in.present["pricing_model"] = true
	}

	if raw, ok := fields["pricing"]; ok {
		s, ok := parseJSONString(raw)
		if !ok || !json.Valid([]byte(s)) {
			return nil, types.NewInvalidParamError("pricing")
		}
		in.Pricing = &s
		in.present["pricing"] = true
	}

	if raw, ok := fields["use_cases"]; ok {
		list, ok := parseJSONStringArray(raw)
		if !ok {
			return nil, types.NewInvalidParamError("use_cases")
		}
		in.UseCases, in.UseCasesSet, in.present["use_cases"] = list, true, true
	}

	if raw, ok := fields["aliases"]; ok {
		list, ok := parseJSONStringArray(raw)
		if !ok {
			return nil, types.NewInvalidParamError("aliases")
		}
		in.Aliases, in.AliasesSet, in.present["aliases"] = list, true, true
	}

	if raw, ok := fields["tags"]; ok {
		list, ok := parseJSONStringArray(raw)
		if !ok {
			return nil, types.NewInvalidParamError("tags")
		}
		in.Tags, in.TagsSet, in.present["tags"] = list, true, true
	}

	if raw, ok := fields["hot_rank"]; ok {
		v, ok := parseJSONInt(raw)
		if !ok {
			return nil, types.NewInvalidParamError("hot_rank")
		}
		in.HotRank, in.present["hot_rank"] = v, true
	}

	if raw, ok := fields["status"]; ok {
		v, ok := parseJSONInt(raw)
		if !ok || (v != 0 && v != 1) {
			return nil, types.NewInvalidParamError("status")
		}
		in.Status, in.present["status"] = int8(v), true
	}

	if raw, ok := fields["featured"]; ok {
		v, ok := parseJSONBool(raw)
		if !ok {
			return nil, types.NewInvalidParamError("featured")
		}
		in.Featured, in.present["featured"] = v, true
	}

	if raw, ok := fields["is_online"]; ok {
		v, ok := parseJSONBool(raw)
		if !ok {
			return nil, types.NewInvalidParamError("is_online")
		}
		in.IsOnline, in.present["is_online"] = v, true
	}

	if raw, ok := fields["access_level"]; ok {
		v, ok := parseJSONInt(raw)
		if !ok || v < 0 || v > 2 {
			return nil, types.NewInvalidParamError("access_level")
		}
		in.AccessLevel, in.present["access_level"] = v, true
	}

	return in, nil
}

func jsonStringListPtr(list []string) *string {
	if list == nil {
		return nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		b = []byte("[]")
	}
	s := string(b)
	return &s
}

func jsonStringList(list []string) string {
	if list == nil {
		list = []string{}
	}
	b, err := json.Marshal(list)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// toolInsertRow 新建工具行（columns 与 tools 表一致；默认 DB 值列不写）。
type toolInsertRow struct {
	ID               uint      `gorm:"column:id;primaryKey;autoIncrement"`
	Name             string    `gorm:"column:name"`
	Slug             string    `gorm:"column:slug"`
	Icon             string    `gorm:"column:icon"`
	Description      string    `gorm:"column:description"`
	OfficialURL      string    `gorm:"column:official_url"`
	DocumentationURL string    `gorm:"column:documentation_url"`
	Pricing          *string   `gorm:"column:pricing"`
	PricingDesc      string    `gorm:"column:pricing_description"`
	CategoryID       uint      `gorm:"column:category_id"`
	Difficulty       string    `gorm:"column:difficulty"`
	PricingModel     *string   `gorm:"column:pricing_model"`
	UseCases         *string   `gorm:"column:use_cases"`
	Aliases          *string   `gorm:"column:aliases"`
	HotRank          int       `gorm:"column:hot_rank"`
	Status           int8      `gorm:"column:status"`
	Featured         bool      `gorm:"column:featured"`
	IsOnline         bool      `gorm:"column:is_online"`
	AccessLevel      int       `gorm:"column:access_level"`
	ReviewStatus     string    `gorm:"column:review_status"`
	SubmittedAt      time.Time `gorm:"column:submitted_at"`
	SubmittedBy      string    `gorm:"column:submitted_by"`
	CreatedBy        string    `gorm:"column:created_by"`
}

func (in *toolWriteInput) toInsertRow(adminID string) *toolInsertRow {
	return &toolInsertRow{
		Name:             in.Name,
		Slug:             in.Slug,
		Icon:             in.Icon,
		Description:      in.Description,
		OfficialURL:      in.OfficialURL,
		DocumentationURL: in.DocumentationURL,
		Pricing:          in.Pricing,
		PricingDesc:      in.PricingDesc,
		CategoryID:       in.CategoryID,
		Difficulty:       in.Difficulty,
		PricingModel:     in.PricingModel,
		UseCases:         jsonStringListPtr(in.UseCases),
		Aliases:          jsonStringListPtr(in.Aliases),
		HotRank:          in.HotRank,
		Status:           in.Status,
		Featured:         in.Featured,
		IsOnline:         in.IsOnline,
		AccessLevel:      in.AccessLevel,
		ReviewStatus:     "approved",
		SubmittedAt:      time.Now(),
		SubmittedBy:      adminID,
		CreatedBy:        adminID,
	}
}

func (in *toolWriteInput) toUpdateMap() map[string]interface{} {
	updates := map[string]interface{}{}
	if in.present["name"] {
		updates["name"] = in.Name
	}
	if in.present["slug"] {
		updates["slug"] = in.Slug
	}
	if in.present["icon"] {
		updates["icon"] = in.Icon
	}
	if in.present["description"] {
		updates["description"] = in.Description
	}
	if in.present["official_url"] {
		updates["official_url"] = in.OfficialURL
	}
	if in.present["documentation_url"] {
		updates["documentation_url"] = in.DocumentationURL
	}
	if in.present["pricing"] {
		updates["pricing"] = *in.Pricing
	}
	if in.present["pricing_description"] {
		updates["pricing_description"] = in.PricingDesc
	}
	if in.present["category_id"] {
		updates["category_id"] = in.CategoryID
	}
	if in.present["difficulty"] {
		updates["difficulty"] = in.Difficulty
	}
	if in.present["pricing_model"] {
		updates["pricing_model"] = *in.PricingModel
	}
	if in.UseCasesSet {
		updates["use_cases"] = jsonStringList(in.UseCases)
	}
	if in.AliasesSet {
		updates["aliases"] = jsonStringList(in.Aliases)
	}
	if in.present["hot_rank"] {
		updates["hot_rank"] = in.HotRank
	}
	if in.present["status"] {
		updates["status"] = in.Status
	}
	if in.present["featured"] {
		updates["featured"] = in.Featured
	}
	if in.present["is_online"] {
		updates["is_online"] = in.IsOnline
	}
	if in.present["access_level"] {
		updates["access_level"] = in.AccessLevel
	}
	return updates
}

// resolveTagIDs 按 slug 查 tool_tags.id（去重保序）；任一 slug 不存在 → 400 invalid tags value。
func resolveTagIDs(db *gorm.DB, slugs []string) ([]uint, error) {
	if len(slugs) == 0 {
		return []uint{}, nil
	}
	seen := make(map[string]bool, len(slugs))
	uniq := make([]string, 0, len(slugs))
	for _, s := range slugs {
		if strings.TrimSpace(s) == "" {
			return nil, types.NewInvalidParamError("tags")
		}
		if !seen[s] {
			seen[s] = true
			uniq = append(uniq, s)
		}
	}
	type tagRow struct {
		ID   uint   `gorm:"column:id"`
		Slug string `gorm:"column:slug"`
	}
	var rows []tagRow
	if err := db.Table("tool_tags").Select("id, slug").Where("slug IN ?", uniq).Find(&rows).Error; err != nil {
		return nil, err
	}
	bySlug := make(map[string]uint, len(rows))
	for _, row := range rows {
		bySlug[row.Slug] = row.ID
	}
	ids := make([]uint, 0, len(uniq))
	for _, s := range uniq {
		id, ok := bySlug[s]
		if !ok {
			return nil, types.NewInvalidParamError("tags")
		}
		ids = append(ids, id)
	}
	return ids, nil
}

type tagRelationInsert struct {
	ToolID uint `gorm:"column:tool_id"`
	TagID  uint `gorm:"column:tag_id"`
}

// insertToolTags 写入标签关系（新建工具时用，无需先删）。
func insertToolTags(tx *gorm.DB, toolID uint, tagIDs []uint) error {
	if len(tagIDs) == 0 {
		return nil
	}
	rows := make([]tagRelationInsert, 0, len(tagIDs))
	for _, tagID := range tagIDs {
		rows = append(rows, tagRelationInsert{ToolID: toolID, TagID: tagID})
	}
	return tx.Table("tool_tag_relations").Create(&rows).Error
}

// replaceToolTags 整体重写 tool_tag_relations（更新时用；tools.tags 旧列不写）。
func replaceToolTags(tx *gorm.DB, toolID uint, tagIDs []uint) error {
	if err := tx.Exec("DELETE FROM tool_tag_relations WHERE tool_id = ?", toolID).Error; err != nil {
		return err
	}
	return insertToolTags(tx, toolID, tagIDs)
}

// ---------------------------------------------------------------------------
// GET /api/admin/tools（/api/admin/tools/pending 兼容别名）
// ---------------------------------------------------------------------------

// ListTools 工具列表：page/page_size/search/review_status/category_id/status
func (h *AdminToolHandler) ListTools(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()

	page := 1
	if raw := q.Get("page"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			page = v
		}
	}
	pageSize := 20
	if raw := q.Get("page_size"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			switch {
			case v > 100:
				pageSize = 100
			case v > 0:
				pageSize = v
			}
		}
	}

	where := "tools.deleted_at IS NULL"
	args := make([]interface{}, 0, 6)

	if search := strings.TrimSpace(q.Get("search")); search != "" {
		like := "%" + search + "%"
		where += " AND (tools.name LIKE ? OR tools.description LIKE ? OR tools.slug LIKE ?)"
		args = append(args, like, like, like)
	}

	if reviewStatus := q.Get("review_status"); reviewStatus != "" {
		if !containsString(toolReviewStatusValues, reviewStatus) {
			httpx.ErrorCtx(ctx, w, types.NewInvalidParamError("review_status"))
			return
		}
		where += " AND tools.review_status = ?"
		args = append(args, reviewStatus)
	}

	if raw := q.Get("category_id"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			httpx.ErrorCtx(ctx, w, types.NewInvalidParamError("category_id"))
			return
		}
		where += " AND tools.category_id = ?"
		args = append(args, v)
	}

	if raw := q.Get("status"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || (v != 0 && v != 1) {
			httpx.ErrorCtx(ctx, w, types.NewInvalidParamError("status"))
			return
		}
		where += " AND tools.status = ?"
		args = append(args, v)
	}

	db := database.GetDB()
	var total int64
	if err := db.Table("tools").Where(where, args...).Count(&total).Error; err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	rows := make([]adminToolRow, 0)
	if err := db.Table("tools").
		Select(adminToolSelectColumns).
		Joins("LEFT JOIN tool_categories ON tool_categories.id = tools.category_id").
		Where(where, args...).
		Order("tools.submitted_at DESC, tools.id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&rows).Error; err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	views, err := loadAdminToolViews(db, rows)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"list":      views,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	}))
}

// ---------------------------------------------------------------------------
// GET /api/admin/tools/:id
// ---------------------------------------------------------------------------

// GetTool 工具详情（含审核历史 reviews）
func (h *AdminToolHandler) GetTool(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := parsePathUint(r, "id")
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	db := database.GetDB()
	view, err := loadAdminToolView(db, id)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if view == nil {
		httpx.ErrorCtx(ctx, w, types.NewNotFoundError(toolNotFoundMessage))
		return
	}

	reviews, err := h.reviewRepo.GetByToolID(ctx, id)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if reviews == nil {
		reviews = []models.ToolReviewRecord{}
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"tool":    view,
		"reviews": reviews,
	}))
}

// ---------------------------------------------------------------------------
// POST /api/admin/tools
// ---------------------------------------------------------------------------

// CreateTool 新建工具
func (h *AdminToolHandler) CreateTool(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	db := database.GetDB()

	fields, err := readJSONObject(r)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	in, err := parseToolWriteInput(fields, true)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	var tagIDs []uint
	if in.TagsSet {
		tagIDs, err = resolveTagIDs(db, in.Tags)
		if err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}

	var slugCount int64
	if err := db.Table("tools").Where("slug = ?", in.Slug).Count(&slugCount).Error; err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	if slugCount > 0 {
		httpx.ErrorCtx(ctx, w, newConflictError(slugExistsMessage))
		return
	}

	row := in.toInsertRow(adminActor(r))
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("tools").Create(row).Error; err != nil {
			return err
		}
		if in.TagsSet {
			if err := insertToolTags(tx, row.ID, tagIDs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			httpx.ErrorCtx(ctx, w, newConflictError(slugExistsMessage))
			return
		}
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	view, err := loadAdminToolView(db, row.ID)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{
		"success": true,
		"id":      row.ID,
		"tool":    view,
	}))
}

// ---------------------------------------------------------------------------
// PUT /api/admin/tools/:id（部分更新）
// ---------------------------------------------------------------------------

// UpdateTool 部分更新：只更新请求体出现的键，数组键出现即整体替换。
func (h *AdminToolHandler) UpdateTool(w http.ResponseWriter, r *http.Request) {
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

	fields, err := readJSONObject(r)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}
	in, err := parseToolWriteInput(fields, false)
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	var tagIDs []uint
	if in.TagsSet {
		tagIDs, err = resolveTagIDs(db, in.Tags)
		if err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
	}

	if in.present["slug"] {
		var slugCount int64
		if err := db.Table("tools").Where("slug = ? AND id <> ?", in.Slug, id).Count(&slugCount).Error; err != nil {
			httpx.ErrorCtx(ctx, w, err)
			return
		}
		if slugCount > 0 {
			httpx.ErrorCtx(ctx, w, newConflictError(slugExistsMessage))
			return
		}
	}

	updates := in.toUpdateMap()
	err = db.Transaction(func(tx *gorm.DB) error {
		if len(updates) > 0 {
			if err := tx.Table("tools").Where("id = ? AND deleted_at IS NULL", id).Updates(updates).Error; err != nil {
				return err
			}
		}
		if in.TagsSet {
			if err := replaceToolTags(tx, id, tagIDs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			httpx.ErrorCtx(ctx, w, newConflictError(slugExistsMessage))
			return
		}
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{"success": true}))
}

// ---------------------------------------------------------------------------
// DELETE /api/admin/tools/:id（软删 deleted_at）
// ---------------------------------------------------------------------------

// DeleteTool 软删除工具；不存在/已删 → 404。
func (h *AdminToolHandler) DeleteTool(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := parsePathUint(r, "id")
	if err != nil {
		httpx.ErrorCtx(ctx, w, err)
		return
	}

	res := database.GetDB().Table("tools").
		Where("id = ? AND deleted_at IS NULL", id).
		Update("deleted_at", gorm.Expr("NOW()"))
	if res.Error != nil {
		httpx.ErrorCtx(ctx, w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		httpx.ErrorCtx(ctx, w, types.NewNotFoundError(toolNotFoundMessage))
		return
	}

	httpx.OkJsonCtx(ctx, w, types.Success(map[string]interface{}{"success": true}))
}
