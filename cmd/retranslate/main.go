// retranslate 一次性补译线上正文仍是英文的文章。
//
// 背景：采集器的幂等检查在翻译之前，译文失败的文章被永久挡住
// （上线时线上有 27 篇正文是纯英文）。补译逻辑已合入采集器
// （processor.go 的 retranslateArticle），这个命令只是把它跑一遍。
//
// 复用采集器自己的配置文件与 DSN，不另写连接参数。
//
// 用法：
//   retranslate --dry-run            只列出待补译的文章
//   retranslate                      执行补译
//   retranslate --limit 50           每次最多补 50 篇
//   retranslate -f etc/crawler-svc.yaml
//
// 重跑：正文里没有中文的文章下次运行还会被捞出来。AI 模块对长文是按块
// 翻译并缓存的（块级缓存 1 小时），所以长文第一次可能因为 nginx 的
// proxy_read_timeout（/api/ai/ 是 180s）被截断，重跑一次就只剩没译完的块，
// 通常能跑完。
//
// 例外：被供应商内容安全拒答的文章（状态 blocked）不会再被捞出来 ——
// 那种文章重译也是同样的结果，只会白烧模型调用。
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

const (
	// chineseRegexpPattern 匹配 CJK 统一表意文字（SQL 侧用）。
	chineseRegexpPattern = "[一-龥]"
	// titleMaxLen articles.title 列宽（varchar(200)，按字符算）。
	titleMaxLen = 200
	// scanPageSize 兜底扫描时每页取多少行。
	scanPageSize = 200
	// notBlockedSQL 排除已被供应商拒答的文章（SQL 侧用）。
	//
	// blocked 的意思是"重译也是同样的结果"（内容安全过滤），再捞出来重试
	// 只是白烧模型调用。IS NULL 那半边是防老库上这列还没填值的情况。
	notBlockedSQL = "(translation_status IS NULL OR translation_status <> 'blocked')"
)

var configFile = flag.String("f", "etc/crawler-svc.yaml", "the config file")

func main() {
	dryRun := flag.Bool("dry-run", false, "只列出待补译的文章，不实际翻译")
	limit := flag.Int("limit", 0, "最多补译多少篇，0 表示不限")
	timeout := flag.Duration("timeout", 15*time.Minute, "单次 AI 翻译请求的超时")
	interval := flag.Duration("interval", 2*time.Second, "每篇之间的间隔，别把模型打爆")
	flag.Parse()

	path := resolveConfigPath(*configFile)
	if path == "" {
		fmt.Fprintf(os.Stderr, "找不到配置文件，依次试过: %s\n", strings.Join(configCandidates(*configFile), ", "))
		os.Exit(1)
	}

	// 复用采集器的配置（DSN、AI 服务地址都在里面）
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
	if !c.AIServer.Enabled {
		fmt.Fprintln(os.Stderr, "提示: 配置里 AIServer.Enabled = false，仍然继续执行")
	}

	db, err := gorm.Open(mysql.Open(c.DataSource.MySQL.DSN), &gorm.Config{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "连接数据库失败: %v\n", err)
		os.Exit(1)
	}

	articles, err := loadPendingArticles(db, *limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "查询待补译文章失败: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("待补译 %d 篇\n", len(articles))
	for _, a := range articles {
		fmt.Printf("  [%d] %s\n", a.ID, a.Title)
	}

	if *dryRun {
		// dry-run 到此为止：不建 AI 客户端，不写库。
		return
	}
	if len(articles) == 0 {
		return
	}

	aiClient := crawler.NewAIClientWithTimeout(c.AIServer.BaseURL, *timeout)
	if c.AIServer.Model != "" {
		aiClient.SetModel(c.AIServer.Model)
	}
	ctx := context.Background()

	ok, blocked, failed := 0, 0, 0
	for i := range articles {
		a := articles[i]
		started := time.Now()

		titleOK, summaryOK, contentOK, err := aiClient.TranslateArticle(ctx, &a)
		if err != nil {
			// 标题译失败时 TranslateArticle 会直接返回，摘要/正文根本没试。
			fmt.Fprintf(os.Stderr, "  翻译出错 [%d]: %v\n", a.ID, err)
		}
		status := crawler.TranslationStatusOf(titleOK, summaryOK, contentOK, crawler.ContainsChinese(a.Content))

		if err := writeBack(db, a, titleOK, summaryOK, contentOK, status); err != nil {
			fmt.Fprintf(os.Stderr, "  回写失败 [%d]: %v\n", a.ID, err)
			failed++
			continue
		}
		switch status {
		case crawler.TranslationStatusOK:
			ok++
			fmt.Printf("  补译成功 [%d] %s (%.1fs)\n", a.ID, a.Title, time.Since(started).Seconds())
		case crawler.TranslationStatusBlocked:
			// 调用成功但正文仍是英文：供应商内容安全拒答（或原样回显）。
			// 这类文章再译也是同样的结果，标成 blocked 就不再重试了。
			blocked++
			fmt.Printf("  供应商拒答 [%d] %s 状态=blocked (%.1fs) —— 译不了，不再重试\n",
				a.ID, a.Title, time.Since(started).Seconds())
		default:
			// partial / failed：这次没译成，下轮还会被捞出来
			failed++
			fmt.Printf("  补译未完成 [%d] 状态=%s (%.1fs) —— 下轮重试\n",
				a.ID, status, time.Since(started).Seconds())
		}

		// 别把模型打爆（智谱有速率限制）
		if i < len(articles)-1 {
			time.Sleep(*interval)
		}
	}

	fmt.Printf("补译完成：成功 %d 篇，供应商拒答 %d 篇（不再重试），未完成 %d 篇（下轮重试）\n", ok, blocked, failed)
	if blocked > 0 {
		fmt.Println("供应商拒答的文章已标记为 blocked：内容安全过滤，重试无用，要人工处理或换翻译模型")
	}
	if failed > 0 {
		fmt.Println("未完成的文章下次运行还会被捞出来（AI 模块按块缓存译文，重跑会快很多）")
	}
}

// writeBack 把译文写回数据库。
//
// 只写"确实译好了"的那几段 —— 没译成功的那段保持原文，不能被空值覆盖掉。
//
// 标题单独一次更新：title 列是 varchar(200)，译文偶尔超长，MySQL 严格模式
// 会直接拒掉整条更新；标题写失败不该连累正文，正文才是这次要补的欠账。
func writeBack(db *gorm.DB, a models.Article, titleOK, summaryOK, contentOK bool, status string) error {
	if titleOK && a.Title != "" {
		title := truncateTitle(a.Title)
		if title != a.Title {
			fmt.Fprintf(os.Stderr, "  标题超长已截断 [%d]: %d 字符\n", a.ID, len([]rune(a.Title)))
		}
		if err := db.Model(&models.Article{}).Where("id = ?", a.ID).Update("title", title).Error; err != nil {
			// 标题写不进去不影响正文，照样往下走。
			fmt.Fprintf(os.Stderr, "  标题回写失败 [%d]: %v\n", a.ID, err)
		}
	}

	return db.Model(&models.Article{}).Where("id = ?", a.ID).
		Updates(buildUpdates(a, summaryOK, contentOK, status)).Error
}

// buildUpdates 拼出要写回数据库的字段。
//
// 只放"确实译好了"的那几段：没译成功的那段保持原文，不能被空值覆盖掉；
// 译好了但内容是空串的也不写，免得把原文抹掉。
//
// 正文额外要求"确实是中文"：供应商拒答时会把内容原样回显英文，
// 那种"译文"写回去等于用回显内容覆盖原文（多半一模一样，但没必要冒险）。
func buildUpdates(a models.Article, summaryOK, contentOK bool, status string) map[string]interface{} {
	updates := map[string]interface{}{
		"translation_status": status,
	}
	if summaryOK && a.Summary != "" {
		updates["summary"] = a.Summary
	}
	if contentOK && a.Content != "" && crawler.ContainsChinese(a.Content) {
		updates["content"] = a.Content
	}
	return updates
}

// truncateTitle 把标题截到列宽以内（varchar(200) 按字符算）。
func truncateTitle(title string) string {
	runes := []rune(title)
	if len(runes) <= titleMaxLen {
		return title
	}
	return string(runes[:titleMaxLen])
}

// loadPendingArticles 查出待补译的文章：正文里没有中文 = 没译好。
//
// 过滤分两条路：
//  1. SQL 过滤（快）：content NOT REGEXP '[一-龥]'。
//     但不同数据库的 REGEXP 引擎对多字节字符类的支持不一样 —— MySQL 5.7 的
//     老正则引擎匹配 [一-龥] 会失灵（认成字面量），那时这条 SQL 会把已译好的
//     文章也捞进来，或者一篇都捞不到。所以先用一条常量 SQL 探一下引擎。
//  2. 引擎不认就退回 Go 侧逐条判断（crawler.ContainsChinese）。
//
// 无论走哪条路，最后都在 Go 侧再过一遍 ContainsChinese：
// 已译好的文章不能再翻一遍（白烧模型配额，还可能把已有译文覆盖成另一种说法）。
func loadPendingArticles(db *gorm.DB, limit int) ([]models.Article, error) {
	if !regexpEngineKnowsChinese(db) {
		fmt.Fprintln(os.Stderr, "提示: 本库 REGEXP 引擎不认多字节字符类，改用 Go 侧逐条判断")
		return scanPendingArticles(db, limit)
	}
	return queryPendingArticles(db, limit)
}

// queryPendingArticles 用 SQL 过滤待补译文章。
func queryPendingArticles(db *gorm.DB, limit int) ([]models.Article, error) {
	// 正则是常量，直接拼进 SQL（不是用户输入）；用参数传正则的话，
	// REGEXP 的右操作数在部分 MySQL 版本上不支持占位符。
	// blocked 的文章不再捞出来重试（供应商拒答，重译也是同样的结果）。
	q := db.Where("content IS NOT NULL AND content <> '' AND content NOT REGEXP '" + chineseRegexpPattern + "' AND " + notBlockedSQL)
	if limit > 0 {
		q = q.Limit(limit)
	}

	var articles []models.Article
	if err := q.Order("id ASC").Find(&articles).Error; err != nil {
		return nil, err
	}
	return filterUntranslated(articles), nil
}

// scanPendingArticles 不依赖 REGEXP 的兜底扫描：按 id 分页把正文拉回 Go 侧判断。
func scanPendingArticles(db *gorm.DB, limit int) ([]models.Article, error) {
	var pending []models.Article
	var lastID uint
	for {
		var batch []models.Article
		err := db.Where("id > ? AND content IS NOT NULL AND content <> '' AND "+notBlockedSQL, lastID).
			Order("id ASC").Limit(scanPageSize).Find(&batch).Error
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}

		for _, a := range batch {
			if crawler.ContainsChinese(a.Content) {
				continue
			}
			if isBlocked(a) {
				continue
			}
			pending = append(pending, a)
			if limit > 0 && len(pending) >= limit {
				return pending, nil
			}
		}
		lastID = batch[len(batch)-1].ID
	}
	return pending, nil
}

// regexpEngineKnowsChinese 探一下本库的 REGEXP 引擎认不认多字节字符类。
//
// 拿常量串试：'中文' REGEXP '[一-龥]' 期望返回 1；返回 0 说明引擎不认
// （MySQL 5.7 的老正则引擎就是这个问题），这时候 SQL 过滤不可信。
func regexpEngineKnowsChinese(db *gorm.DB) bool {
	// 正则是常量，直接拼进 SQL：REGEXP 的右操作数在部分 MySQL 版本上
	// 不接受占位符，探针不该因为这个原因挂掉。
	row := db.Raw("SELECT '中文' REGEXP '" + chineseRegexpPattern + "'").Row()
	var matched int
	if err := row.Scan(&matched); err != nil {
		fmt.Fprintf(os.Stderr, "提示: REGEXP 探针失败(%v)，改用 Go 侧逐条判断\n", err)
		return false
	}
	return matched == 1
}

// filterUntranslated 去掉正文里已经有中文的文章，以及已被供应商拒答的文章。
func filterUntranslated(articles []models.Article) []models.Article {
	out := make([]models.Article, 0, len(articles))
	for _, a := range articles {
		if crawler.ContainsChinese(a.Content) {
			continue
		}
		if isBlocked(a) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// isBlocked 文章是否已被供应商拒答（内容安全过滤）。
//
// 这类文章重译也是同样的结果 —— 标成 blocked 就不再捞出来重试了。
func isBlocked(a models.Article) bool {
	return a.TranslationStatus == crawler.TranslationStatusBlocked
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
