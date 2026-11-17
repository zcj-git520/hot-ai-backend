package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"hot-ai-backend/apps/course-import-svc/internal/fetcher"
	gf "hot-ai-backend/apps/course-import-svc/internal/fetcher"
	"hot-ai-backend/apps/course-import-svc/internal/handler"
	"hot-ai-backend/apps/course-import-svc/internal/scheduler"
	"hot-ai-backend/apps/course-import-svc/internal/source"
	"hot-ai-backend/apps/course-import-svc/internal/syncer"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"

	"hot-ai-backend/internal/database"
)

//go:embed sources/*.yaml
var embeddedSources embed.FS

var configFile = flag.String("f", "apps/course-import-svc/etc/course-import-svc.yaml", "the config file")

// CourseImportConf 服务配置
type CourseImportConf struct {
	rest.RestConf
	DataSource struct {
		MySQL struct {
			DSN string `json:",optional"`
		}
	}
	Sync struct {
		Concurrency int    `json:",default=5"`
		MaxRetries  int    `json:",default=3"`
		TimeoutSec  int    `json:",default=30"`
		SourcesDir  string `json:",default=sources"`
		Enabled     bool   `json:",default=false"`
	}
	LogSection struct {
		Mode     string `json:",default=console"`
		Level    string `json:",default=info"`
		Encoding string `json:",default=plain"`
	} `json:",optional"` // 改名避免与 rest.RestConf.Log 冲突
	GitHub struct {
		Token string `json:",default="`
	}
}

func main() {
	flag.Parse()

	var c CourseImportConf
	if err := conf.Load(*configFile, &c); err != nil {
		fmt.Fprintf(os.Stderr, "load config error: %v\n", err)
		os.Exit(1)
	}

	// 初始化数据库
	if c.DataSource.MySQL.DSN != "" {
		dbConfig, err := database.ParseDSN(c.DataSource.MySQL.DSN)
		if err != nil {
			fmt.Fprintf(os.Stderr, "parse DSN error: %v\n", err)
			os.Exit(1)
		}
		if err := database.InitDB(*dbConfig); err != nil {
			fmt.Fprintf(os.Stderr, "init database error: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("[course-import-svc] database initialized successfully")
	} else {
		fmt.Fprintln(os.Stderr, "[course-import-svc] DSN not configured")
		os.Exit(1)
	}

	// 应用 schema 变更（幂等：列存在会报错被忽略）
	applyBootstrapSchema()

	// 上下文（用于优雅退出）
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 加载源定义：优先使用 embed，外部 SourcesDir 作为覆盖（不存在则忽略）
	sources, err := source.LoadAllEmbedded(embeddedSources, "sources")
	if err != nil || len(sources) == 0 {
		// 回退到外部目录
		exeDir, _ := os.Getwd()
		sourcesAbs, _ := filepath.Abs(c.Sync.SourcesDir)
		if !filepath.IsAbs(c.Sync.SourcesDir) {
			exe, _ := os.Executable()
			exeDir = filepath.Dir(exe)
			// 也尝试 上一级/sources（更贴近 repository layout）
			candidates := []string{
				filepath.Join(exeDir, c.Sync.SourcesDir),
				filepath.Join(exeDir, "..", c.Sync.SourcesDir),
				filepath.Join(exeDir, "..", "..", "apps", "course-import-svc", c.Sync.SourcesDir),
			}
			for _, p := range candidates {
				if st, err := os.Stat(p); err == nil && st.IsDir() {
					sourcesAbs, _ = filepath.Abs(p)
					break
				}
			}
		}
		if sourcesAbs != "" {
			loaded, lerr := source.LoadAll(sourcesAbs)
			if lerr == nil {
				sources = loaded
				fmt.Printf("[course-import-svc] loaded %d source(s) from %s (fallback)\n", len(sources), sourcesAbs)
			}
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "[course-import-svc] failed to load sources: %v\n", err)
		sources = []*source.SourceConfig{}
	}
	registry := source.NewRegistry(sources)
	fmt.Printf("[course-import-svc] loaded %d source(s) total\n", len(sources))

	// 创建 fetcher 与 syncer
	ghFetcher := gf.NewGitHubFetcher(c.GitHub.Token, c.Sync.TimeoutSec, c.Sync.MaxRetries, c.Sync.Concurrency)
	_ = fetcher.Fetcher(ghFetcher) // 类型断言校验
	syncerSvc := syncer.New(registry, ghFetcher)

	// HTTP server
	// 同步可能耗时较长（拉取+解析+入库），给一个 5min 超时避免慢调用被自动 503
	server := rest.MustNewServer(c.RestConf, rest.WithCors())
	defer server.Stop()

	// 同步路由
	sourcesH := handler.NewSourcesHandler(registry)
	syncH := handler.NewSyncHandler(syncerSvc, registry)
	logsH := handler.NewLogsHandler()

	wrap := func(h func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			h(w, r)
		}
	}

	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/course-import/sources",
		Handler: wrap(sourcesH.List).ServeHTTP,
	})
	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/course-import/sync",
		Handler: wrap(syncH.Sync).ServeHTTP,
	})
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/course-import/logs",
		Handler: wrap(logsH.List).ServeHTTP,
	})
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/course-import/logs/:id",
		Handler: wrap(logsH.Get).ServeHTTP,
	})

	// 启动 scheduler（可选）
	if c.Sync.Enabled {
		go scheduler.Start(ctx, registry, syncerSvc)
		fmt.Println("[course-import-svc] scheduler ENABLED")
	} else {
		fmt.Println("[course-import-svc] scheduler DISABLED")
	}

	// 优雅退出
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-quit
		fmt.Println("[course-import-svc] shutdown signal received")
		cancel()
		time.Sleep(1 * time.Second)
		server.Stop()
	}()

	fmt.Printf("[course-import-svc] starting at %s:%d...\n", c.Host, c.Port)
	server.Start()
}

// applyBootstrapSchema 在启动时保证 course-import 所需的列与表存在
// 注意：这是给 dev 用的快速 bootstrap；生产环境应通过正式 migration 021 应用
func applyBootstrapSchema() {
	db := database.GetDB()
	stmts := []string{
		`ALTER TABLE learning_paths ADD COLUMN source_id VARCHAR(64) NULL COMMENT '外部源标识, NULL=管理员手工创建'`,
		`ALTER TABLE learning_paths ADD COLUMN source_url VARCHAR(500) NULL COMMENT '外部源详情链接'`,
		`ALTER TABLE learning_paths ADD COLUMN source_meta JSON NULL COMMENT '同步时的元信息快照'`,
		`ALTER TABLE learning_paths ADD COLUMN last_synced_at DATETIME NULL COMMENT '最后一次同步成功时间'`,
		`ALTER TABLE learning_paths ADD INDEX idx_source (source_id)`,
		`ALTER TABLE path_chapters ADD COLUMN source_chapter_key VARCHAR(255) NULL COMMENT '源内的章节标识(通常是文件相对路径)'`,
		`ALTER TABLE path_chapters ADD COLUMN content_hash CHAR(64) NULL COMMENT '内容 sha256, 用于判断是否真有变化'`,
		`ALTER TABLE path_chapters ADD INDEX idx_source_key (path_id, source_chapter_key)`,
		`CREATE TABLE IF NOT EXISTS course_sync_log (
			id              INT AUTO_INCREMENT PRIMARY KEY,
			source_id       VARCHAR(64)    NOT NULL,
			trigger_type    ENUM('manual','scheduled') NOT NULL,
			status          ENUM('running','success','failed','partial') NOT NULL,
			started_at      DATETIME       NOT NULL,
			finished_at     DATETIME       NULL,
			duration_ms     INT            NULL,
			stats           JSON           NULL,
			error_message   TEXT           NULL,
			operator        VARCHAR(64)    NULL,
			INDEX idx_source_time (source_id, started_at DESC)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT '课程同步日志'`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			// "Duplicate column name" / "Duplicate key name" / "Table exists" 视为成功
			msg := err.Error()
			if strings.Contains(msg, "Duplicate column name") ||
				strings.Contains(msg, "Duplicate key name") ||
				strings.Contains(msg, "already exists") {
				continue
			}
			fmt.Fprintf(os.Stderr, "[course-import-svc] schema bootstrap warning: %v\n", err)
		}
	}
	fmt.Println("[course-import-svc] schema bootstrap done")
}
