package main

import (
	"flag"
	"fmt"
	"hot-ai-backend/apps/auth-sec/handler"
	"hot-ai-backend/apps/auth-sec/middleware"
	"net/http"
	"os"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/utils/mailutil"
)

var configFile = flag.String("f", "apps/auth-sec/etc/auth.yaml", "the config file")

// GatewayConf 网关配置
type GatewayConf struct {
	rest.RestConf
	Auth struct {
		AccessSecret string `json:",default=your-secret-key-change-in-production"`
		AccessExpire int    `json:",default=86400"`
	}
	// 数据库配置
	DataSource struct {
		MySQL struct {
			DSN string `json:",optional"`
		}
	}
	// 邮件配置
	Mail struct {
		SMTPServer string `json:",optional, default="`
		SMTPPort   int    `json:",default=587"`
		Username   string `json:",optional"`
		Password   string `json:",optional"`
		FromName   string `json:",default=Hot AI"`
		FromEmail  string `json:",optional"`
	}
	// 推送配置（站内通知 + 退订）
	Push struct {
		// Enabled 推送功能总开关。关掉即停止投递，但保留代码与数据。
		Enabled bool `json:",default=true"`
		// BaseURL 对外可访问的站点根地址（退订链接用）
		BaseURL string `json:",default=http://1.15.230.107"`
		// SiteName 站点名（留空时在代码里兜底成 "Hot AI" ——
		// struct tag 里写 default=Hot AI 会带空格，go vet 的 structtag 检查会报警告）
		SiteName string `json:",optional"`
		// SupportEmail 发件人 / 联系邮箱
		SupportEmail string `json:",optional"`
		// UnsubscribeSecret 退订 token 的签名密钥（必填）
		UnsubscribeSecret string `json:",optional"`
		// MaxArticlesPerEmail 单封邮件最多几篇
		MaxArticlesPerEmail int `json:",default=10"`
		// TestRecipient 测试收件人重定向（空 = 不重定向）。
		// 网关本身不发推送邮件；这里只是为了和 push-worker / weekly-digest
		// 三处配置口径一致（运维写同一个值）。
		TestRecipient string `json:",optional"`
	}
}

func main() {
	flag.Parse()

	var c GatewayConf
	if err := conf.Load(*configFile, &c); err != nil {
		fmt.Fprintf(os.Stderr, "load config error: %v\n", err)
		os.Exit(1)
	}

	// 统一 JSON 错误响应：*types.APIError 按 Code 返回（401/403/404/…），
	// 其余普通错误保持 400 + 原 message（仅响应体由纯文本改为 JSON）
	handler.SetupErrorHandler()

	// 初始化数据库
	if c.DataSource.MySQL.DSN != "" {
		// 从 DSN 字符串解析数据库配置
		dbConfig, err := database.ParseDSN(c.DataSource.MySQL.DSN)
		if err != nil {
			fmt.Fprintf(os.Stderr, "parse DSN error: %v\n", err)
			os.Exit(1)
		}

		if err := database.InitDB(*dbConfig); err != nil {
			fmt.Fprintf(os.Stderr, "init database error: %v\n", err)
			os.Exit(1)
		}

		//// 自动迁移表结构
		//if err := database.AutoMigrate(); err != nil {
		//	fmt.Fprintf(os.Stderr, "auto migrate error: %v\n", err)
		//	os.Exit(1)
		//}

		fmt.Println("Database initialized successfully")
	} else {
		fmt.Println("[警告] 未配置数据库，将使用内存模式（仅用于测试）")
	}

	// 创建服务器
	server := rest.MustNewServer(c.RestConf, rest.WithCors())
	defer server.Stop()

	// 中间件
	authMiddleware := middleware.NewAuthMiddleware(c.Auth.AccessSecret, int64(c.Auth.AccessExpire))

	// 初始化服务层（依赖注入）
	userRepo := repository.NewUserRepository()
	favoriteRepo := repository.NewFavoriteRepository()
	authService := service.NewAuthService(userRepo, favoriteRepo, c.Auth.AccessSecret)
	userService := service.NewUserService(userRepo, favoriteRepo)
	favoriteService := service.NewFavoriteService(favoriteRepo)

	// 初始化学习路径服务
	learningPathRepo := repository.NewLearningPathRepository()
	learningPathService := service.NewLearningPathService(learningPathRepo)

	// 初始化文章服务
	articleRepo := repository.NewArticleRepository()
	articleService := service.NewArticleService(articleRepo)

	// 初始化职业服务
	professionRepo := repository.NewProfessionRepository()
	professionService := service.NewProfessionService(professionRepo)

	// 初始化工具服务
	toolDB, err := database.GetDB().DB()
	if err != nil {
		fmt.Fprintf(os.Stderr, "get database connection error: %v\n", err)
		os.Exit(1)
	}
	toolRepo := repository.NewToolRepository(toolDB)
	toolService := service.NewToolService(toolRepo)

	// 初始化推送模块（站内通知 + 退订）
	//
	// 发信本身不在网关里跑 —— 那是 cmd/push-worker 的活。
	// 网关只提供两件事：
	//   1) 站内通知的读写接口（前端铃铛 / 通知列表页）
	//   2) 退订端点（邮件里的链接落地处，免登录）
	pushRepo := repository.NewPushRepository()
	notificationRepo := repository.NewNotificationRepository()
	notificationService := service.NewNotificationService(notificationRepo)
	unsubscribeService := service.NewUnsubscribeService(pushRepo, userRepo, c.Push.UnsubscribeSecret)

	// 「关掉某个邮件开关 → 写退订记录」的联动需要退订仓储
	userService.SetPushRepository(pushRepo)

	// 配置邮件服务
	if c.Mail.SMTPServer != "" {
		authService.SetSMTPConfig(&mailutil.SMTPConfig{
			Server:    c.Mail.SMTPServer,
			Port:      c.Mail.SMTPPort,
			Username:  c.Mail.Username,
			Password:  c.Mail.Password,
			FromName:  c.Mail.FromName,
			FromEmail: c.Mail.FromEmail,
		})
	} else {
		fmt.Println("[提示] 未配置 SMTP，将使用日志模式发送邮件验证码")
	}

	// 注册业务路由
	registerRoutes(server, authMiddleware, authService, userService, favoriteService, learningPathService, articleService, professionService, toolService, notificationService, unsubscribeService)

	fmt.Printf("Starting gateway at %s:%d...\n", c.Host, c.Port)

	server.Start()
}

// registerRoutes 注册所有业务路由
func registerRoutes(server *rest.Server, authMiddleware *middleware.AuthMiddleware, authService *service.AuthService, userService *service.UserService, favoriteService *service.FavoriteService, learningPathService *service.LearningPathService, articleService *service.ArticleService, professionService *service.ProfessionService, toolService *service.ToolService, notificationService *service.NotificationService, unsubscribeService *service.UnsubscribeService) {
	// 创建处理器并注入依赖
	authHandler := handler.NewAuthHandler()
	authHandler.SetAuthService(authService)

	// 创建用户处理器并注入依赖
	userHandler := handler.NewUserHandler(userService, favoriteService)

	// 创建首页处理器
	homeHandler := handler.NewHomeHandler(articleService, professionService, learningPathService, userService, toolService)

	// 创建站内通知处理器
	notificationHandler := handler.NewNotificationHandler(notificationService)

	// 创建退订处理器（免登录）
	unsubscribeHandler := handler.NewUnsubscribeHandler(unsubscribeService)

	// ===== 认证路由 (公开) =====
	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/auth/register",
		Handler: authHandler.Register,
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/auth/send-registration-code",
		Handler: authHandler.SendRegistrationCode,
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/auth/login",
		Handler: authHandler.Login,
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/auth/refresh",
		Handler: authHandler.RefreshToken,
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/auth/send-verification-email",
		Handler: authHandler.SendVerificationEmail,
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/auth/verify-email",
		Handler: authHandler.VerifyEmail,
	})

	// ===== 认证路由 (需要认证) =====
	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/auth/logout",
		Handler: authMiddleware.Handle(authHandler.Logout),
	})

	// ===== 用户路由 (需要认证) =====
	// 获取/更新用户资料
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/user/profile",
		Handler: authMiddleware.Handle(userHandler.GetProfile),
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodPut,
		Path:    "/api/user/profile",
		Handler: authMiddleware.Handle(userHandler.UpdateProfile),
	})

	// 更新用户偏好
	server.AddRoute(rest.Route{
		Method:  http.MethodPut,
		Path:    "/api/user/preferences",
		Handler: authMiddleware.Handle(userHandler.UpdatePreferences),
	})

	// 修改密码
	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/user/change-password",
		Handler: authMiddleware.Handle(userHandler.ChangePassword),
	})

	// 收藏管理
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/user/favorites",
		Handler: authMiddleware.Handle(userHandler.GetFavorites),
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/user/favorites",
		Handler: authMiddleware.Handle(userHandler.AddFavorite),
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodDelete,
		Path:    "/api/user/favorites/:id",
		Handler: authMiddleware.Handle(userHandler.DeleteFavorite),
	})

	// ===== 退订路由 (免登录) =====
	// token 自证身份，所以不需要登录态 —— 用户点邮件里的链接直接落地生效。
	//
	// GET  → HTML 确认页（浏览器点链接）
	// POST → 200 JSON（RFC 8058 一键退订，邮件客户端用）
	//
	// ⚠️ 复用已有的 /api/user/ nginx location，不需要改 nginx。
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/user/unsubscribe",
		Handler: unsubscribeHandler.Unsubscribe,
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/user/unsubscribe",
		Handler: unsubscribeHandler.UnsubscribeOneClick,
	})

	// ===== 站内通知路由 (需要认证) =====
	//
	// ⚠️ nginx 硬约束：生产 nginx 是精确匹配 location 列表，
	// 新前缀 /api/notifications 必须同步加 location（不带尾斜杠），
	// 否则会落到前端兜底路由。见交付说明。
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/notifications",
		Handler: authMiddleware.Handle(notificationHandler.GetNotifications),
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/notifications/unread-count",
		Handler: authMiddleware.Handle(notificationHandler.GetUnreadCount),
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/notifications/:id/read",
		Handler: authMiddleware.Handle(notificationHandler.MarkNotificationRead),
	})

	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    "/api/notifications/read-all",
		Handler: authMiddleware.Handle(notificationHandler.MarkAllNotificationsRead),
	})

	// ===== 首页路由 (公开) =====
	// 获取首页统计数据
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/home/stats",
		Handler: homeHandler.GetHomeStats,
	})

	// 获取热门话题
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/home/topics",
		Handler: homeHandler.GetHomeTopics,
	})

	// 获取热门排行
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/api/home/rankings",
		Handler: homeHandler.GetHomeRankings,
	})
}
