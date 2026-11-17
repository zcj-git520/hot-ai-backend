package main

import (
	"context"
	"flag"
	"fmt"
	"hot-ai-backend/apps/learning-path-svc/handler"
	"net/http"
	"os"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"

	"hot-ai-backend/internal/access"
	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/middleware"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/service"
)

var configFile = flag.String("f", "apps/learning-path-svc/etc/learning-path-svc.yaml", "the config file")

// LearningPathSvcConf 学习路径服务配置
type LearningPathSvcConf struct {
	rest.RestConf
	// 数据库配置
	DataSource struct {
		MySQL struct {
			DSN string `json:",optional"`
		}
	}
	// JWT 配置
	Auth struct {
		AccessSecret string `json:",default=your-secret-key-change-in-production"`
		AccessExpire int    `json:",default=86400"`
	}
	// 付费墙开关：true=按级别拦截（默认），false=全员可读完整内容
	Paywall struct {
		Enabled bool `json:",default=false"`
	}
}

func main() {
	flag.Parse()

	var c LearningPathSvcConf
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

		fmt.Println("Database initialized successfully")
	} else {
		fmt.Println("[警告] 未配置数据库")
		os.Exit(1)
	}

	// 创建服务器
	server := rest.MustNewServer(c.RestConf, rest.WithCors())
	defer server.Stop()

	// 初始化仓储层
	learningPathRepo := repository.NewLearningPathRepository()

	// 付费墙开关：true 按 level 拦截；false 全员可读完整内容
	access.SetPaywallEnabled(c.Paywall.Enabled)
	fmt.Printf("[config] paywall enabled=%v\n", access.PaywallEnabled())

	// 初始化服务层
	learningPathService := service.NewLearningPathService(learningPathRepo)

	// 注册路由
	registerRoutes(server, c.Auth.AccessSecret, learningPathService)

	fmt.Printf("Starting learning-path-svc at %s:%d...\n", c.Host, c.Port)
	server.Start()
}

// registerRoutes 注册路由
func registerRoutes(server *rest.Server, jwtSecret string, learningPathService *service.LearningPathService) {
	// 创建处理器
	learningPathHandler := handler.NewLearningPathHandler(learningPathService)

	// OptionalAuth 中间件：JWT level<2 时回查 DB 拿最新 level
	userRepo := repository.NewUserRepository()
	resolveLevel := func(ctx context.Context, userID string) int {
		u, err := userRepo.GetByID(ctx, userID)
		if err != nil || u == nil {
			return 0
		}
		return access.ComputeLevel(u)
	}
	optAuth := middleware.OptionalAuth(jwtSecret, resolveLevel)
	wrapFunc := func(h func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			h(w, r)
		}
	}

	// ===== 学习路径路由 =====
	// 获取路径列表
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths",
		Handler: optAuth(wrapFunc(learningPathHandler.GetLearningPaths)).ServeHTTP,
	})

	// 根据ID获取路径详情
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths/:id",
		Handler: optAuth(wrapFunc(learningPathHandler.GetLearningPathByID)).ServeHTTP,
	})

	// 根据slug获取路径详情
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths/slug/:slug",
		Handler: optAuth(wrapFunc(learningPathHandler.GetLearningPathBySlug)).ServeHTTP,
	})

	// 获取推荐路径
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths/featured",
		Handler: optAuth(wrapFunc(learningPathHandler.GetFeaturedPaths)).ServeHTTP,
	})

	// 获取难度等级信息
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths/levels",
		Handler: optAuth(wrapFunc(learningPathHandler.GetLevelInfo)).ServeHTTP,
	})

	// ===== 章线路由 =====
	// 获取路径的所有章节
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths/:path_id/chapters",
		Handler: optAuth(wrapFunc(learningPathHandler.GetPathChapters)).ServeHTTP,
	})

	// 根据章节ID获取详情
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths/chapters/:chapter_id",
		Handler: optAuth(wrapFunc(learningPathHandler.GetChapterByID)).ServeHTTP,
	})

	// 根据路径slug和章节slug获取章节详情
	// 注意：这里必须带中间的 "chapters" 字面量。
	// 原来写成 "/api/learning-paths/:path_slug/:chapter_slug" 时，
	// 它和上面的 "/api/learning-paths/:path_id/chapters" 在第 4 段冲突
	// （一个是字面量、一个是参数）。go-zero 的路由树用 map 遍历兄弟节点，
	// 顺序是随机的，所以请求 "/api/learning-paths/1/chapters" 会有约 1/3 概率
	// 命中"按 slug 取章节"的 handler，返回"路径不存在"。
	// 加上字面量后两条路由的第 4 段都是 "chapters"，共享同一个节点，匹配唯一。
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths/:path_slug/chapters/:chapter_slug",
		Handler: optAuth(wrapFunc(learningPathHandler.GetChapterBySlug)).ServeHTTP,
	})

	// ===== 学习进度路由 (需要登录) =====
	// 获取用户的学习进度
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths/progress",
		Handler: optAuth(wrapFunc(learningPathHandler.GetPathProgress)).ServeHTTP,
	})

	// 获取用户已完成的章节列表
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths/completed-chapters",
		Handler: optAuth(wrapFunc(learningPathHandler.GetCompletedChapters)).ServeHTTP,
	})

	// 保存学习进度
	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/learning-paths/progress",
		Handler: optAuth(wrapFunc(learningPathHandler.SaveProgress)).ServeHTTP,
	})

	// 获取路径学习仪表盘
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/learning-paths/dashboard",
		Handler: optAuth(wrapFunc(learningPathHandler.GetPathDashboard)).ServeHTTP,
	})
}
