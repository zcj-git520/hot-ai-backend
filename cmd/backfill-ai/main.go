// backfill-ai 补跑存量文章的 AI 产出，以及文章-工具关联兜底回填。
//
// 背景：新代码上线前入库的文章没有 AI 审核产出、没有编辑按语、没有职业影响，
// 前台的 AI 徽章是空的 —— 用户会看到「一半文章有徽章一半没有」。
// 这个命令把缺口补齐。
//
// 两种模式（--mode）：
//   - ai（默认）：补跑存量文章的 AI 产出（写回 ai_directness / key_points /
//     profession_impacts 等，并把 enrich 产出的 related_tool_slugs 写成
//     article_tool_relation(source='ai')，最多 3 条/篇）。
//   - rel-tools：只做文章-工具关联兜底回填 —— 存量文章的标题/摘要命中
//     tools.slug / tools.name / tools.aliases（大小写不敏感包含）→ 写
//     article_tool_relation(source='ai', score=0)，幂等 INSERT IGNORE，
//     不覆盖已有 manual 行。不调 AI，不需要 AIServer.BaseURL。
//     （也可用 --tool-relations-only 等价开启。）
//
// 只补 AI 产出 / 关联，不碰译文（译文由 cmd/retranslate 负责）。
//
// AI 调用走 AIServer.BaseURL（nginx 入口），不是直连 AI 模块 ——
// /api/ai/ 前缀由 nginx 映射到 AI 模块的 /api/。
//
// 前置条件：ai 模式必须先执行迁移 025（articles 表加 key_points / ai_reason /
// keywords / profession_impacts 四列）；rel-tools 模式必须先执行迁移 027（建
// article_tool_relation）、026/028（tools.aliases 列与种子），否则查询会报
// Unknown column / Table doesn't exist。
//
// 用法：
//
//	backfill-ai --dry-run            只列出待补跑的文章
//	backfill-ai                      执行补跑
//	backfill-ai --limit 50           每次最多补 50 篇
//	backfill-ai --mode=rel-tools     只做文章-工具关联兜底回填
//	backfill-ai --mode=rel-tools --dry-run   只列出兜底回填会命中的文章/工具
//	backfill-ai --tool-relations-only        等价于 --mode=rel-tools
//	backfill-ai -f etc/crawler-svc.yaml
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/conf"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"hot-ai-backend/internal/crawler"
	"hot-ai-backend/internal/models"
)

// 运行模式
const (
	// modeAI 默认模式：补跑存量文章的 AI 产出（原有行为）
	modeAI = "ai"
	// modeRelTools 只做文章-工具关联兜底回填（标题/摘要命中工具名/别名，不调 AI）
	modeRelTools = "rel-tools"
)

// pendingSQL 待补跑文章的扫描条件（SQL 侧）。
//
// ai_directness 为空 = 没有审核产出；
// profession_impacts 为 NULL 或空数组 = 没有职业影响。
//
// MariaDB 的 JSON 是 LONGTEXT 的别名（迁移 025 里写的是 type:json），
// 所以拿 '[]' 比较是可行的；真 MySQL 的 JSON 列这样比也对。
const pendingSQL = "(ai_directness = '' OR ai_directness IS NULL " +
	"OR profession_impacts IS NULL OR profession_impacts = '[]')"

var configFile = flag.String("f", "etc/crawler-svc.yaml", "配置文件")

// needsBackfill 判断这篇文章缺不缺 AI 产出。
func needsBackfill(a models.Article) bool {
	if a.AIDirectness == "" {
		return true
	}
	return len(a.ProfessionImpacts) == 0
}

// toProfessionImpacts 把职业影响转成能落 JSON 列的形状
func toProfessionImpacts(impacts []models.ProfessionImpact) models.JSONPathList {
	out := make(models.JSONPathList, 0, len(impacts))
	for _, imp := range impacts {
		out = append(out, map[string]interface{}{
			"profession": imp.Profession,
			"relevance":  imp.Relevance,
			"reason":     imp.Reason,
		})
	}
	return out
}

// resolveMode 把 --mode 与 --tool-relations-only 合并成最终模式。
//   - 默认 ai（保持旧用法不变）；
//   - --tool-relations-only 等价于 --mode=rel-tools；
//   - 两个同时给且都是 rel-tools 也行；--mode 给非法值报错。
func resolveMode(mode string, toolRelationsOnly bool) (string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = modeAI
	}
	if toolRelationsOnly {
		if mode != modeAI && mode != modeRelTools {
			return "", fmt.Errorf("未知的 --mode=%q（可选: %s / %s）", mode, modeAI, modeRelTools)
		}
		return modeRelTools, nil
	}
	switch mode {
	case modeAI, modeRelTools:
		return mode, nil
	default:
		return "", fmt.Errorf("未知的 --mode=%q（可选: %s / %s）", mode, modeAI, modeRelTools)
	}
}

func main() {
	dryRun := flag.Bool("dry-run", false, "只列出待处理的文章，不实际调用 AI / 不写库")
	limit := flag.Int("limit", 0, "最多处理多少篇（ai 模式=待补跑文章数；rel-tools 模式=命中文章数），0 表示不限")
	interval := flag.Duration("interval", 2*time.Second, "每篇之间的间隔，别把模型打爆（仅 ai 模式）")
	modeFlag := flag.String("mode", modeAI, "运行模式：ai=补跑存量文章的 AI 产出（默认）；rel-tools=只做文章-工具关联兜底回填")
	toolRelationsOnly := flag.Bool("tool-relations-only", false, "等价于 --mode=rel-tools：只做文章-工具关联兜底回填（不调 AI）")
	flag.Parse()

	mode, err := resolveMode(*modeFlag, *toolRelationsOnly)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		flag.Usage()
		os.Exit(2)
	}

	path := resolveConfigPath(*configFile)
	if path == "" {
		fmt.Fprintf(os.Stderr, "找不到配置文件，依次试过: %s\n", strings.Join(configCandidates(*configFile), ", "))
		os.Exit(1)
	}

	var c crawler.CrawlerConf
	if err := conf.Load(path, &c); err != nil {
		fmt.Fprintf(os.Stderr, "加载配置失败: %v\n", err)
		os.Exit(1)
	}
	if c.DataSource.MySQL.DSN == "" {
		fmt.Fprintln(os.Stderr, "配置里没有 DataSource.MySQL.DSN")
		os.Exit(1)
	}
	// rel-tools 模式不调 AI，不需要 AIServer.BaseURL；只有 ai 模式才强制要求。
	if mode == modeAI && c.AIServer.BaseURL == "" {
		fmt.Fprintln(os.Stderr, "配置里没有 AIServer.BaseURL，不知道往哪调 AI")
		os.Exit(1)
	}

	db, err := gorm.Open(mysql.Open(c.DataSource.MySQL.DSN), &gorm.Config{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "连接数据库失败: %v\n", err)
		os.Exit(1)
	}

	if mode == modeRelTools {
		if err := backfillToolRelations(db, *dryRun, *limit); err != nil {
			fmt.Fprintf(os.Stderr, "文章-工具关联兜底回填失败: %v\n", err)
			if strings.Contains(err.Error(), "Unknown column") || strings.Contains(err.Error(), "doesn't exist") {
				fmt.Fprintln(os.Stderr, "提示: 先执行迁移 026（tools.aliases 列）与 027（article_tool_relation 表）再跑这个命令")
			}
			os.Exit(1)
		}
		return
	}

	pending, err := loadPendingArticles(db, *limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "查询待补跑文章失败: %v\n", err)
		if strings.Contains(err.Error(), "Unknown column") {
			fmt.Fprintln(os.Stderr, "提示: articles 表缺列 —— 先执行迁移 025_article_editorial_ai.sql 再跑这个命令")
		}
		os.Exit(1)
	}

	fmt.Printf("待补跑 %d 篇\n", len(pending))
	for _, a := range pending {
		fmt.Printf("  [%d] %s\n", a.ID, a.Title)
	}
	if *dryRun {
		// dry-run 到此为止：不建 AI 客户端，不调模型，不写库。
		return
	}
	if len(pending) == 0 {
		return
	}

	// 职业清单 —— 让模型顺带输出「本文影响哪些职业」
	var professionNames []string
	if err := db.Model(&models.Profession{}).
		Where("status = ?", 1).
		Order("sort_order ASC").
		Pluck("name", &professionNames).Error; err != nil {
		// 查不到职业清单不该中断补跑 —— 只是少一段职业影响而已。
		fmt.Fprintf(os.Stderr, "查职业清单失败: %v\n", err)
	}
	fmt.Printf("职业清单 %d 个\n", len(professionNames))

	// 候选工具清单（在线工具）—— 让模型顺带输出 related_tool_slugs。
	// 查不到工具清单不该中断补跑，只是这批文章不产出工具关联（之后可用 --mode=rel-tools 兜底）。
	tools, err := crawler.LoadOnlineToolsForEnrich(db)
	if err != nil {
		fmt.Fprintf(os.Stderr, "查工具清单失败: %v\n", err)
		tools = nil
	}
	fmt.Printf("候选工具 %d 个\n", len(tools))
	toolRefs := crawler.ToolCandidatesToAIToolRefs(tools)

	aiClient := crawler.NewAIClient(c.AIServer.BaseURL)
	if c.AIServer.Model != "" {
		aiClient.SetModel(c.AIServer.Model)
	}
	ctx := context.Background()

	ok, failed := 0, 0
	for i, a := range pending {
		result, err := aiClient.AnalyzeArticle(ctx, a.Title, a.Content, professionNames, toolRefs)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  补跑失败 [%d]: %v\n", a.ID, err)
			failed++
		} else if err := writeBack(db, a.ID, result); err != nil {
			fmt.Fprintf(os.Stderr, "  回写失败 [%d]: %v\n", a.ID, err)
			failed++
		} else {
			// enrich 产出的 related_tool_slugs → article_tool_relation(source='ai')。
			// 写关联失败只记日志，不影响本次补跑结果（文章字段已经回写成功）。
			if len(result.RelatedToolSlugs) > 0 {
				if n, relErr := crawler.WriteAIArticleToolRelations(db, a.ID, result.RelatedToolSlugs, tools); relErr != nil {
					fmt.Fprintf(os.Stderr, "  写工具关联失败 [%d]（不影响文章补跑结果）: %v\n", a.ID, relErr)
				} else if n > 0 {
					fmt.Printf("  写入工具关联 %d 条 [%d] %s\n", n, a.ID, strings.Join(result.RelatedToolSlugs, ", "))
				}
			}
			ok++
			fmt.Printf("  补跑成功 [%d] %s（要点 %d 条，职业影响 %d 个）\n",
				a.ID, a.Title, len(result.KeyPoints), len(result.ProfessionImpacts))
		}

		// 别把模型打爆（智谱有速率限制）
		if i < len(pending)-1 {
			time.Sleep(*interval)
		}
	}

	fmt.Printf("补跑完成：成功 %d 篇，失败 %d 篇\n", ok, failed)
	if failed > 0 {
		fmt.Println("失败的文章下次运行还会被捞出来（缺的还是缺，会重试）")
	}
}

// toolRelationArticle 兜底回填只需要 id/title/summary —— 不拉 content 等长文本。
type toolRelationArticle struct {
	ID      uint   `gorm:"column:id"`
	Title   string `gorm:"column:title"`
	Summary string `gorm:"column:summary"`
}

// loadPublishedArticlesForToolRelations 取存量已发布文章（status=1，只要 id/title/summary）。
func loadPublishedArticlesForToolRelations(db *gorm.DB) ([]toolRelationArticle, error) {
	var articles []toolRelationArticle
	err := db.Table("articles").
		Select("id, title, summary").
		Where("status = ?", 1).
		Order("id ASC").
		Find(&articles).Error
	return articles, err
}

// backfillToolRelations 存量文章兜底回填文章-工具关联（PRD §5.2 来源 3）。
//
// 口径：
//   - 候选 = tools 表在线工具（status=1 AND is_online=1 AND deleted_at IS NULL），
//     匹配 key = tools.slug + tools.name + tools.aliases（JSON 数组）；
//   - articles 取 status=1（已发布），只读 id/title/summary；
//   - 标题或摘要大小写不敏感包含任一 key → 命中该工具；标题命中优先，最多 3 个/篇；
//   - 写入复用 crawler.WriteAIArticleToolRelations：source='ai'、score=0.000、
//     INSERT IGNORE 幂等（UNIQUE(article_id, tool_id)），已有 manual 行原样保留、
//     不覆盖（后台「确认」把 ai→manual 之后的 manual 行同样不会被改回 ai）；
//   - dry-run 只打印命中结果，不写库；
//   - limit > 0 时最多处理 limit 篇「命中」的文章。
func backfillToolRelations(db *gorm.DB, dryRun bool, limit int) error {
	tools, err := crawler.LoadOnlineToolsForEnrich(db)
	if err != nil {
		return fmt.Errorf("查在线工具失败: %w", err)
	}
	if len(tools) == 0 {
		fmt.Println("没有在线工具候选，无需回填")
		return nil
	}
	fmt.Printf("在线工具候选 %d 个\n", len(tools))

	articles, err := loadPublishedArticlesForToolRelations(db)
	if err != nil {
		return fmt.Errorf("查文章失败: %w", err)
	}
	fmt.Printf("扫描已发布文章 %d 篇\n", len(articles))

	hitArticles, written := 0, 0
	failed := 0
	for _, a := range articles {
		slugs := crawler.MatchToolSlugs(a.Title, a.Summary, tools)
		if len(slugs) == 0 {
			continue
		}
		hitArticles++
		matched := strings.Join(slugs, ", ")

		if dryRun {
			fmt.Printf("  [dry-run] 文章 %d %s → %s\n", a.ID, a.Title, matched)
		} else {
			n, werr := crawler.WriteAIArticleToolRelations(db, a.ID, slugs, tools)
			if werr != nil {
				fmt.Fprintf(os.Stderr, "  写关联失败 [%d]: %v\n", a.ID, werr)
				failed++
			}
			written += n
			fmt.Printf("  文章 %d %s → %s（新增 %d 条）\n", a.ID, a.Title, matched, n)
		}

		if limit > 0 && hitArticles >= limit {
			break
		}
	}

	if dryRun {
		fmt.Printf("dry-run 完成：命中 %d 篇文章（未写库）；去掉 --dry-run 即执行\n", hitArticles)
		return nil
	}
	fmt.Printf("兜底回填完成：命中 %d 篇文章，新增 %d 条关联（已有行保持不动）\n", hitArticles, written)
	if failed > 0 {
		// 有失败就以非零退出码收尾，方便运维/脚本发现；重跑是安全的（INSERT IGNORE 幂等）。
		return fmt.Errorf("%d 篇文章写关联失败（详见 stderr，可重跑）", failed)
	}
	return nil
}

// loadPendingArticles 查出待补跑的文章。
//
// SQL 侧先粗筛（没有审核产出 或 没有职业影响），Go 侧再用 needsBackfill
// 精筛一遍 —— 两层口径一致，SQL 只是为了少拉几行。
//
// limit 是在 Go 侧精筛之后才生效的：--limit 50 表示「真的补 50 篇」，
// 而不是「SQL 捞 50 行、再从中挑 50 篇」。
func loadPendingArticles(db *gorm.DB, limit int) ([]models.Article, error) {
	var candidates []models.Article
	if err := db.Where(pendingSQL).Order("id ASC").Find(&candidates).Error; err != nil {
		return nil, err
	}

	pending := make([]models.Article, 0, len(candidates))
	for _, a := range candidates {
		if !needsBackfill(a) {
			continue
		}
		pending = append(pending, a)
		if limit > 0 && len(pending) >= limit {
			break
		}
	}
	return pending, nil
}

// writeBack 把 AI 产出写回数据库。
//
// 只写模型真的产出了的字段：模型没给 key_points / keywords /
// profession_impacts 时，保留库里原有的值，不拿空值覆盖。
//
// 不动 category —— 分类是采集时定的，改已发布文章的分类风险大，
// 不属于「补 AI 产出」这件事。
func writeBack(db *gorm.DB, id uint, result *crawler.AIArticleResponse) error {
	if result == nil {
		return fmt.Errorf("AI 返回空结果")
	}

	updates := map[string]interface{}{
		"ai_directness":      result.AIDirectness,
		"ai_relevance_score": result.AIRelevanceScore,
		"ai_confidence":      result.Confidence,
		"depth_level":        result.DepthLevel,
		"depth_score":        result.DepthScore,
		"ai_reason":          result.Reason,
	}
	if len(result.KeyPoints) > 0 {
		updates["key_points"] = models.JSONStringList(result.KeyPoints)
	}
	if len(result.Keywords) > 0 {
		updates["keywords"] = models.JSONStringList(result.Keywords)
	}
	if len(result.ProfessionImpacts) > 0 {
		updates["profession_impacts"] = toProfessionImpacts(result.ProfessionImpacts)
	}
	if result.Summary != "" {
		updates["summary"] = result.Summary
	}

	return db.Model(&models.Article{}).Where("id = ?", id).Updates(updates).Error
}

// resolveConfigPath 找配置文件，返回实际可用的路径；都找不到就返回空串。
func resolveConfigPath(path string) string {
	for _, c := range configCandidates(path) {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// configCandidates 列出可能的配置文件位置。
//
// 默认的 etc/crawler-svc.yaml 是按线上部署目录写的（采集服务在自己的目录下跑，
// -f etc/crawler-svc.yaml）；在本仓库里跑要退到 apps/crawler-svc/etc/。
func configCandidates(path string) []string {
	candidates := []string{path}
	if filepath.Base(path) == "crawler-svc.yaml" {
		candidates = append(candidates, filepath.Join("apps", "crawler-svc", "etc", "crawler-svc.yaml"))
	}
	return candidates
}
