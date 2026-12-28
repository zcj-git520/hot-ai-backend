package crawler

import (
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/zeromicro/go-zero/core/logx"
	"gorm.io/gorm"
)

// 文章 ↔ 工具关联（PRD §5.2，T10）。
//
// enrich 产出 related_tool_slugs（0–3 个）→ 本文件把 slug 映射成 tool_id 写
// article_tool_relation(source='ai')；存量文章兜底回填（标题/摘要命中工具名/别名）也复用这里的写入。
//
// 写入约束：
//   - 只写候选清单里的工具（候选 = tools 表在线工具：status=1 AND is_online=1 AND deleted_at IS NULL）；
//   - 幂等：INSERT IGNORE 依赖 UNIQUE(article_id, tool_id)，已存在的行（尤其是 source='manual'）原样保留；
//   - 每篇文章最多写 MaxArticleToolRelations（3）条，与文章详情 related_tools 的展示上限一致；
//   - 写失败由调用方只记日志，不影响文章发布 / 其它 enrich 落库。

// MaxArticleToolRelations 单篇文章最多写入的 AI 工具关联数（= enrich 产出 & 详情展示上限 3）。
const MaxArticleToolRelations = 3

// ToolCandidate enrich / 兜底回填用的工具候选（tools 表的只读快照）。
type ToolCandidate struct {
	ID      uint
	Slug    string
	Name    string
	Aliases []string
}

// MatchKeys 兜底匹配用的一组 key：slug + name + aliases（去掉首尾空白与空串）。
func (t ToolCandidate) MatchKeys() []string {
	keys := make([]string, 0, 2+len(t.Aliases))
	for _, k := range append([]string{t.Slug, t.Name}, t.Aliases...) {
		if k = strings.TrimSpace(k); k != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

// LoadOnlineToolsForEnrich 查在线工具候选（id / slug / name / aliases）。
//
// 只取在线工具：status=1 AND is_online=1 AND deleted_at IS NULL（与读接口统一口径）。
func LoadOnlineToolsForEnrich(db *gorm.DB) ([]ToolCandidate, error) {
	if db == nil {
		return nil, nil
	}

	type toolRow struct {
		ID      uint           `gorm:"column:id"`
		Slug    string         `gorm:"column:slug"`
		Name    string         `gorm:"column:name"`
		Aliases sql.NullString `gorm:"column:aliases"`
	}
	var rows []toolRow
	if err := db.Table("tools").
		Select("id, slug, name, aliases").
		Where("status = ? AND is_online = ? AND deleted_at IS NULL", 1, 1).
		Order("id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}

	out := make([]ToolCandidate, 0, len(rows))
	for _, r := range rows {
		slug := strings.TrimSpace(r.Slug)
		if slug == "" || r.ID == 0 {
			continue
		}
		out = append(out, ToolCandidate{
			ID:      r.ID,
			Slug:    slug,
			Name:    strings.TrimSpace(r.Name),
			Aliases: parseToolAliases(r.Aliases),
		})
	}
	return out, nil
}

// parseToolAliases 解析 tools.aliases（JSON 字符串数组）；NULL / 非法 JSON → nil。
//
// MariaDB 的 JSON 是 LONGTEXT 别名、MySQL 的 JSON 驱动返回 []byte，sql.NullString 都能接住。
func parseToolAliases(raw sql.NullString) []string {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw.String), &out); err != nil {
		logx.Errorf("解析 tools.aliases 失败（按无别名处理）: %v", err)
		return nil
	}
	return out
}

// ToolCandidatesToAIToolRefs 把候选转成 /api/enrich 的 tools 入参（[{slug, name, aliases?}]）。
func ToolCandidatesToAIToolRefs(tools []ToolCandidate) []AIToolRef {
	if len(tools) == 0 {
		return nil
	}
	refs := make([]AIToolRef, 0, len(tools))
	for _, t := range tools {
		if t.Slug == "" {
			continue
		}
		refs = append(refs, AIToolRef{Slug: t.Slug, Name: t.Name, Aliases: t.Aliases})
	}
	return refs
}

// MatchToolSlugs 存量兜底匹配：标题/摘要（大小写不敏感）包含 工具的 slug / name / alias
// → 返回命中的规范 slug（去重，最多 MaxArticleToolRelations 个）。
//
// 规则：
//   - 同一工具只要命中任一 key 就算命中（slug / name / aliases 任一）；
//   - 标题命中优先于「仅摘要命中」（先扫标题再扫摘要）；
//   - 空标题/空摘要不匹配（空串包含任何 key 的语义不成立）；
//   - 结果按候选顺序（tools.id ASC）稳定输出。
func MatchToolSlugs(title, summary string, tools []ToolCandidate) []string {
	if len(tools) == 0 {
		return nil
	}
	titleLower := strings.ToLower(title)
	summaryLower := strings.ToLower(summary)

	out := make([]string, 0, MaxArticleToolRelations)
	seen := make(map[string]bool, MaxArticleToolRelations)

	collect := func(text string) bool {
		if text == "" {
			return false
		}
		for _, tool := range tools {
			key := strings.ToLower(strings.TrimSpace(tool.Slug))
			if key == "" || seen[key] {
				continue
			}
			if containsAnyKey(text, tool.MatchKeys()) {
				seen[key] = true
				out = append(out, tool.Slug)
				if len(out) >= MaxArticleToolRelations {
					return true
				}
			}
		}
		return false
	}

	if collect(titleLower) {
		return out
	}
	collect(summaryLower)
	return out
}

// containsAnyKey 判断（已转小写的）文本是否包含任一 key（key 也转小写、去掉空串）。
func containsAnyKey(textLower string, keys []string) bool {
	for _, k := range keys {
		k = strings.ToLower(strings.TrimSpace(k))
		if k != "" && strings.Contains(textLower, k) {
			return true
		}
	}
	return false
}

// WriteAIArticleToolRelations 把 related_tool_slugs 映射成 tool_id 写 article_tool_relation。
//
// SQL 策略：
//
//		INSERT IGNORE INTO `article_tool_relation` (`article_id`, `tool_id`, `source`, `score`)
//		VALUES (?, ?, 'ai', 0)
//
//	  - source 固定 'ai'；score 用 0.000（模型只给 slug 不给置信度，不编分数）；
//	  - INSERT IGNORE 靠 UNIQUE(article_id, tool_id) 幂等：重复跑不新增行，且已存在的行
//	    （包括 source='manual' 的人工/种子关联）原样保留 —— manual 优先，不会被 ai 覆盖；
//	  - 只写候选清单里有的 slug（大小写不敏感映射），清单外的丢弃；
//	  - 同一工具去重；最多 MaxArticleToolRelations 条；
//	  - created_at 交给表默认值 CURRENT_TIMESTAMP；
//	  - 单条失败只记日志并继续写后面的 slug，最后返回 firstErr 供调用方记录（调用方不得因此中断发布）。
//
// 返回值 written = 实际新增的行数（INSERT IGNORE 命中已存在行时 RowsAffected=0，不计入）。
func WriteAIArticleToolRelations(db *gorm.DB, articleID uint, slugs []string, tools []ToolCandidate) (int, error) {
	if db == nil || articleID == 0 || len(slugs) == 0 || len(tools) == 0 {
		return 0, nil
	}

	// slug（小写）→ tool_id
	bySlug := make(map[string]uint, len(tools))
	for _, t := range tools {
		key := strings.ToLower(strings.TrimSpace(t.Slug))
		if key == "" || t.ID == 0 {
			continue
		}
		if _, dup := bySlug[key]; !dup {
			bySlug[key] = t.ID
		}
	}

	written := 0
	attempted := 0
	seenTool := make(map[uint]bool, MaxArticleToolRelations)
	var firstErr error

	for _, raw := range slugs {
		key := strings.ToLower(strings.TrimSpace(raw))
		toolID, ok := bySlug[key]
		if !ok || seenTool[toolID] {
			// 不在候选清单（不存在/已下线/已删）或重复 → 丢弃
			continue
		}
		seenTool[toolID] = true
		attempted++

		res := db.Exec(
			"INSERT IGNORE INTO `article_tool_relation` (`article_id`, `tool_id`, `source`, `score`) VALUES (?, ?, 'ai', ?)",
			articleID, toolID, 0.0,
		)
		if res.Error != nil {
			logx.Errorf("写文章-工具关联失败（article_id=%d, tool_id=%d, slug=%s）: %v", articleID, toolID, key, res.Error)
			if firstErr == nil {
				firstErr = res.Error
			}
		} else if res.RowsAffected > 0 {
			written += int(res.RowsAffected)
		}

		if attempted >= MaxArticleToolRelations {
			break
		}
	}
	return written, firstErr
}
