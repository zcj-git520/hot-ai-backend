package source

import (
	"strings"
)

// SourceConfig 描述一个外部源（YAML 顶层结构）
type SourceConfig struct {
	Source    SourceMeta `yaml:"source"`
	Github    GithubSpec `yaml:"github"`
	Chapter   ChapterSpec `yaml:"chapter"`
	Path      PathSpec   `yaml:"path"`
	Sync      SyncSpec   `yaml:"sync"`
}

// SourceMeta 源的元信息
type SourceMeta struct {
	ID      string `yaml:"id"`
	Name    string `yaml:"name"`
	Type    string `yaml:"type"`     // github | api | upload
	Enabled bool   `yaml:"enabled"`
}

// GithubSpec GitHub 类型源的具体配置
type GithubSpec struct {
	Owner       string `yaml:"owner"`
	Repo        string `yaml:"repo"`
	Branch      string `yaml:"branch"`
	ContentRoot string `yaml:"content_root"`
}

// ChapterSpec 章节提取规则
type ChapterSpec struct {
	Pattern    string         `yaml:"pattern"`
	OrderField string         `yaml:"order_field"`
	TitleField string         `yaml:"title_field"`
	ContentField string       `yaml:"content_field"`
	ExternalLinks ExternalLinkSpec `yaml:"external_links"`
}

// ExternalLinkSpec 外部链接提取配置
type ExternalLinkSpec struct {
	ExtractFrom   string `yaml:"extract_from"` // section
	SectionMarker string `yaml:"section_marker"`
	Format        string `yaml:"format"` // markdown_list | none
}

// PathSpec 同步生成的 learning_paths 默认值
type PathSpec struct {
	Title          string `yaml:"title"`
	Difficulty     string `yaml:"difficulty"`
	Description    string `yaml:"description"`
	EstimatedHours int    `yaml:"estimated_hours"`
	CoverImage     string `yaml:"cover_image"`
}

// SyncSpec 同步行为配置
type SyncSpec struct {
	Mode     string         `yaml:"mode"`     // incremental | full
	Schedule string         `yaml:"schedule"` // cron
	Strategy FieldStrategy  `yaml:"field_strategy"`
}

// FieldStrategy 字段策略
type FieldStrategy struct {
	SystemFields   []string `yaml:"system_fields"`
	PreserveFields []string `yaml:"preserve_fields"`
}

// Validate 校验 SourceConfig 完整性
func (s *SourceConfig) Validate() error {
	if s.Source.ID == "" {
		return ErrInvalidConfig("source.id missing")
	}
	if s.Source.Type != "" && s.Source.Type != "github" {
		// v1 仅允许 github
		// 但为了方便，type 留空时也按 github 处理
		if s.Source.Type != "github" {
			return ErrInvalidConfig("source.type must be github in v1")
		}
	}
	if s.Source.Type == "github" {
		if s.Github.Owner == "" || s.Github.Repo == "" {
			return ErrInvalidConfig("github.owner / repo missing")
		}
	}
	if s.Chapter.Pattern == "" {
		s.Chapter.Pattern = `^(?:第[一二三四五六七八九十百]+章|[\d]+[\\.\\s]).+\\.md$`
	}
	if s.Chapter.OrderField == "" {
		s.Chapter.OrderField = "filename"
	}
	if s.Chapter.TitleField == "" {
		s.Chapter.TitleField = "h1"
	}
	if s.Chapter.ContentField == "" {
		s.Chapter.ContentField = "body"
	}
	if s.Path.Title == "" {
		s.Path.Title = s.Source.Name
	}
	if s.Path.Difficulty == "" {
		s.Path.Difficulty = "beginner"
	}
	if len(s.Sync.Strategy.SystemFields) == 0 {
		s.Sync.Strategy.SystemFields = []string{"title", "content", "video_url", "external_links"}
	}
	if len(s.Sync.Strategy.PreserveFields) == 0 {
		s.Sync.Strategy.PreserveFields = []string{"is_free", "order_index", "estimated_hours", "is_featured", "status"}
	}
	if s.Sync.Mode == "" {
		s.Sync.Mode = "incremental"
	}
	return nil
}

// ValError 自定义错误
type ValError struct{ msg string }

func (e *ValError) Error() string { return e.msg }
func ErrInvalidConfig(s string) error {
	return &ValError{"invalid source config: " + s}
}

// RawContentRoot 拼接 raw 内容根路径前缀（如 docs/）
func (s *SourceConfig) RawPrefix() string {
	root := strings.Trim(s.Github.ContentRoot, "/")
	if root == "" {
		return ""
	}
	return root + "/"
}

// BranchOrDefault 安全取分支
func (s *SourceConfig) BranchOrDefault() string {
	if s.Github.Branch == "" {
		return "main"
	}
	return s.Github.Branch
}

// SlugFromSource 由 source.id 派生 slug
func (s *SourceConfig) SlugFromSource() string {
	return strings.ReplaceAll(strings.ToLower(s.Source.ID), "_", "-")
}

// BuildSlugForChapter 由文件相对路径派生 chapter slug（仅 ASCII 容错）
func BuildSlugForChapter(relPath string) string {
	relPath = strings.TrimSuffix(relPath, ".md")
	relPath = strings.TrimSuffix(relPath, ".markdown")
	// 中文段落保留，特殊字符替换为 -
	out := make([]rune, 0, len(relPath))
	for _, r := range relPath {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			out = append(out, r)
		} else if r > 127 {
			// 保留中文等 CJK 字符（保留 raw，让前端/数据库支持 utf8mb4）
			out = append(out, r)
		} else {
			out = append(out, '-')
		}
	}
	slug := strings.Trim(strings.TrimSpace(string(out)), "-")
	if slug == "" {
		slug = "chapter"
	}
	return slug
}
