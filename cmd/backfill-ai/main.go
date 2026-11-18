// backfill-ai 补跑存量文章的 AI 产出。
//
// 背景：新代码上线前入库的文章没有 AI 审核产出、没有编辑按语、没有职业影响，
// 前台的 AI 徽章是空的 —— 用户会看到「一半文章有徽章一半没有」。
// 这个命令把缺口补齐。
//
// 只补 AI 产出，不碰译文（译文由 cmd/retranslate 负责）。
//
// AI 调用走 AIServer.BaseURL（nginx 入口），不是直连 AI 模块 ——
// /api/ai/ 前缀由 nginx 映射到 AI 模块的 /api/。
//
// 前置条件：必须先执行迁移 025（articles 表加 key_points / ai_reason /
// keywords / profession_impacts 四列），否则查询会报 Unknown column。
//
// 用法：
//   backfill-ai --dry-run            只列出待补跑的文章
//   backfill-ai                      执行补跑
//   backfill-ai --limit 50           每次最多补 50 篇
//   backfill-ai -f etc/crawler-svc.yaml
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

func main() {
	dryRun := flag.Bool("dry-run", false, "只列出待补跑的文章，不实际调用 AI")
	limit := flag.Int("limit", 0, "最多补跑多少篇，0 表示不限")
	interval := flag.Duration("interval", 2*time.Second, "每篇之间的间隔，别把模型打爆")
	flag.Parse()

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
	if c.AIServer.BaseURL == "" {
		fmt.Fprintln(os.Stderr, "配置里没有 AIServer.BaseURL，不知道往哪调 AI")
		os.Exit(1)
	}

	db, err := gorm.Open(mysql.Open(c.DataSource.MySQL.DSN), &gorm.Config{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "连接数据库失败: %v\n", err)
		os.Exit(1)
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

	aiClient := crawler.NewAIClient(c.AIServer.BaseURL)
	if c.AIServer.Model != "" {
		aiClient.SetModel(c.AIServer.Model)
	}
	ctx := context.Background()

	ok, failed := 0, 0
	for i, a := range pending {
		result, err := aiClient.AnalyzeArticle(ctx, a.Title, a.Content, professionNames)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  补跑失败 [%d]: %v\n", a.ID, err)
			failed++
		} else if err := writeBack(db, a.ID, result); err != nil {
			fmt.Fprintf(os.Stderr, "  回写失败 [%d]: %v\n", a.ID, err)
			failed++
		} else {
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
