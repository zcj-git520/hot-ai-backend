package main

import (
	"context"
	"flag"
	"fmt"
	"hot-ai-backend/apps/tool-svc/handler"
	"net/http"
	"os"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
	"hot-ai-backend/internal/access"
	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/middleware"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/types"
)

var configFile = flag.String("f", "apps/tool-svc/etc/tool-svc.yaml", "the config file")

// ToolSvcConf 工具服务配置
type ToolSvcConf struct {
	rest.RestConf
	// 数据库配置
	DataSource struct {
		MySQL struct {
			DSN string `json:",optional"`
		}
	}
	// JWT 配置（与 auth-sec / content-svc 同名字段写法）
	// AccessSecret 取值优先级：环境变量 TOOL_SVC_AUTH_ACCESS_SECRET > yaml 的 Auth.AccessSecret > 默认值；
	// 生产环境必须与 auth-sec（网关）的 Auth.AccessSecret 保持一致，否则 OptionalAuth 解析失败、is_favorited 恒为 false。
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

	c, err := loadConfig(*configFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config error: %v\n", err)
		os.Exit(1)
	}

	// 统一 JSON 错误响应：*types.APIError 按 Code 返回（400/404/409/…），
	// 其余未分类错误统一 500 + "internal server error"（不泄露 SQL / 内部错误文本）
	types.SetupErrorHandler("tool-svc")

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
	sqlDB, err := database.GetDB().DB()
	if err != nil {
		fmt.Fprintf(os.Stderr, "get sql.DB error: %v\n", err)
		os.Exit(1)
	}
	toolRepo := repository.NewToolRepository(sqlDB)

	// 付费墙开关：true 按 level 拦截；false 全员可读完整内容
	access.SetPaywallEnabled(c.Paywall.Enabled)
	fmt.Printf("[config] paywall enabled=%v\n", access.PaywallEnabled())

	// 初始化服务层
	toolService := service.NewToolService(toolRepo)

	// 注册路由
	registerRoutes(server, c.Auth.AccessSecret, toolService)

	fmt.Printf("Starting tool-svc at %s:%d...\n", c.Host, c.Port)
	server.Start()
}

// authAccessSecretEnv 环境变量名：设置后覆盖 yaml 的 Auth.AccessSecret（便于运维注入与 auth-sec 同值的 secret）
const authAccessSecretEnv = "TOOL_SVC_AUTH_ACCESS_SECRET"

// loadConfig 加载配置；未配置 Auth 段时 AccessSecret/AccessExpire 走默认值（不配也能起，行为与改造前一致）。
func loadConfig(path string) (ToolSvcConf, error) {
	var c ToolSvcConf
	if err := conf.Load(path, &c); err != nil {
		return c, err
	}
	if secret := os.Getenv(authAccessSecretEnv); secret != "" {
		c.Auth.AccessSecret = secret
	}
	return c, nil
}

// registerRoutes 注册路由
func registerRoutes(server *rest.Server, jwtSecret string, toolService *service.ToolService) {
	// 创建处理器
	toolHandler := handler.NewToolServiceHandler(toolService)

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

	// ===== 工具路由 =====
	// 工具类别
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/tools/categories",
		Handler: optAuth(wrapFunc(toolHandler.ToolCategories)).ServeHTTP,
	})

	// 工具列表
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/tools",
		Handler: optAuth(wrapFunc(toolHandler.ToolList)).ServeHTTP,
	})

	// 按职业推荐（静态段，与 /api/tools/:slug 同级；go-zero 搜索树静态段优先于参数段，不会被详情吃掉）
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/tools/recommend",
		Handler: optAuth(wrapFunc(toolHandler.ToolRecommend)).ServeHTTP,
	})

	// P1 功能占位路由（静态段，P0 返回 404 JSON，不被 /api/tools/:slug 吃掉）
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/tools/compare",
		Handler: toolHandler.ToolComparePlaceholder,
	})
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/tools/search",
		Handler: toolHandler.ToolSearchPlaceholder,
	})

	// 工具详情（通过slug）
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/tools/:slug",
		Handler: optAuth(wrapFunc(toolHandler.ToolDetail)).ServeHTTP,
	})

	// 工具详情（通过id）
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/tools/id/:id",
		Handler: optAuth(wrapFunc(toolHandler.ToolDetailByID)).ServeHTTP,
	})
}
