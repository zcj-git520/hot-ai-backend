// push-worker 文章推送 worker。
//
// 职责：轮询 article_publish_events（outbox）里待处理的事件，
// 给订阅用户发邮件 + 写站内通知。
//
// 为什么是独立进程而不是采集器里的一个 goroutine：
//   - smtp.SendMail 是同步阻塞的（单封 0.5~3 秒）。放在采集器里，
//     发信会把「采集 + 发信」两条链路绑在一起 —— 发信慢就采集积压。
//   - 采集器的生命周期是「跑一轮就结束」，推送 worker 是常驻的。
//   - 采集器重启不能影响推送（反之亦然）。
//
// 用法：
//
//	push-worker -f etc/push-worker.yaml            # 常驻轮询
//	push-worker -f etc/push-worker.yaml --once     # 只跑一轮就退出（调试用）
//	push-worker -f etc/push-worker.yaml --dry-run  # 预演：只读 + 打日志，
//	                                                 # 不写库、不发信（不改事件状态）
//
// 幂等保证：
//   - 同一篇文章对同一用户只推一次：article_digest_items.uk_user_article
//   - 同一用户同一小时最多 1 封：email_deliveries.uk_delivery
//   - 同一篇文章只入队一次：article_publish_events.uk_article_event
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zeromicro/go-zero/core/conf"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/utils/mailutil"

	"github.com/zeromicro/go-zero/core/logx"
)

// WorkerConf push-worker 的配置。
type WorkerConf struct {
	Name       string `json:",optional"`
	DataSource struct {
		MySQL struct {
			DSN string `json:",optional"`
		}
	}
	// Mail SMTP 配置（与网关的 Mail 段同构）
	Mail struct {
		SMTPServer string `json:",optional"`
		SMTPPort   int    `json:",default=587"`
		Username   string `json:",optional"`
		Password   string `json:",optional"`
		FromName   string `json:",optional"`
		FromEmail  string `json:",optional"`
	}
	// Push 推送配置
	Push struct {
		// Enabled 推送总开关。关掉即停止一切投递，但保留代码与数据。
		Enabled bool `json:",default=true"`
		// SiteName 邮件抬头显示的站点名
		SiteName string `json:",optional"`
		// BaseURL 对外可访问的站点根地址（拼文章链接与退订链接）
		BaseURL string `json:",default=http://1.15.230.107"`
		// SupportEmail 发件人 / 联系邮箱
		SupportEmail string `json:",optional"`
		// UnsubscribeSecret 退订 token 的签名密钥（必填）
		UnsubscribeSecret string `json:",optional"`
		// TestRecipient 测试收件人重定向（空 = 不重定向，行为完全不变）
		// 非空时所有推送邮件都寄到这个地址，投递记录仍按 user_id 归属。
		TestRecipient string `json:",optional"`
		// MaxArticlesPerEmail 单封邮件最多几篇
		// ⚠️ 仅在 NewContentEmailEnabled=true 时生效
		MaxArticlesPerEmail int `json:",default=10"`
		// NewContentEmailEnabled 即时邮件通道开关。
		// 默认 false —— owner 2026-12-30 指示「每天最多发一封邮件，
		// 前一天的即可，不能一直发」。邮件改由 cmd/daily-digest 每日汇总发送，
		// push-worker 只负责写站内通知。翻成 true 可回退到旧行为。
		NewContentEmailEnabled bool `json:",default=false"`
		// SendConcurrency 并发发信数（单封 SMTP 往返 0.5~3 秒，串行会拖死 worker）
		SendConcurrency int `json:",default=5"`
		// MaxDeliveryFailures 同一用户连续投递失败多少次后不再自动重试
		MaxDeliveryFailures int `json:",default=3"`
		// FailureWindowHours 投递失败次数的统计窗口（小时）
		FailureWindowHours int `json:",default=24"`
		// PollIntervalSeconds 轮询间隔（秒）
		PollIntervalSeconds int `json:",default=30"`
		// BatchSize 单轮最多处理多少条事件
		BatchSize int `json:",default=100"`
	}
	Log struct {
		Mode     string `json:",default=console"`
		Path     string `json:",optional"`
		Level    string `json:",default=info"`
		Encoding string `json:",default=plain"`
	}
}

var configFile = flag.String("f", "apps/push-worker/etc/push-worker.yaml", "配置文件路径")
var once = flag.Bool("once", false, "只跑一轮就退出（调试用）")
var dryRun = flag.Bool("dry-run", false, "预演：只读 + 打日志，不写库、不发信")

func main() {
	flag.Parse()

	var c WorkerConf
	if err := conf.Load(*configFile, &c); err != nil {
		fmt.Fprintf(os.Stderr, "load config error: %v\n", err)
		os.Exit(1)
	}

	initLog(c)

	// 站点名/发件人名兜底。
	// （没在 struct tag 里写 default=Hot AI —— 那个写法带空格，
	//  go vet 的 structtag 检查会报警告；在代码里兜底更干净。）
	if c.Mail.FromName == "" {
		c.Mail.FromName = "Hot AI"
	}
	if c.Push.SiteName == "" {
		c.Push.SiteName = "Hot AI"
	}

	if c.DataSource.MySQL.DSN == "" {
		fmt.Fprintln(os.Stderr, "配置里没有 DataSource.MySQL.DSN")
		os.Exit(1)
	}
	if !c.Push.Enabled {
		logx.Info("Push.Enabled=false，推送 worker 不做任何投递（代码与数据保留）")
		// 开关关着就直接退出 —— 让 systemd 能观察到「没在跑」，
		// 而不是进程活着却什么都不做。
		return
	}
	if c.Push.UnsubscribeSecret == "" {
		fmt.Fprintln(os.Stderr, "配置里没有 Push.UnsubscribeSecret（退订链接无法签发）")
		os.Exit(1)
	}

	db, err := gorm.Open(mysql.Open(c.DataSource.MySQL.DSN), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect db error: %v\n", err)
		os.Exit(1)
	}
	// 让 repository 层用得上这个连接（repository 都走 database.GetDB()）
	if err := database.InitDBFromGorm(db); err != nil {
		fmt.Fprintf(os.Stderr, "init database error: %v\n", err)
		os.Exit(1)
	}

	var smtpConfig *mailutil.SMTPConfig
	if c.Mail.SMTPServer != "" {
		smtpConfig = &mailutil.SMTPConfig{
			Server:    c.Mail.SMTPServer,
			Port:      c.Mail.SMTPPort,
			Username:  c.Mail.Username,
			Password:  c.Mail.Password,
			FromName:  c.Mail.FromName,
			FromEmail: c.Mail.FromEmail,
		}
	} else {
		logx.Errorf("未配置 SMTP，邮件只打印日志不发信（开发模式）")
	}

	pushRepo := repository.NewPushRepository()
	userRepo := repository.NewUserRepository()
	articleRepo := repository.NewArticleRepository()
	notifRepo := repository.NewNotificationRepository()

	pushService := service.NewPushService(pushRepo, userRepo, articleRepo, notifRepo, smtpConfig, &service.PushConfig{
		Enabled:                c.Push.Enabled,
		DryRun:                 *dryRun,
		SiteName:               c.Push.SiteName,
		BaseURL:                c.Push.BaseURL,
		SupportEmail:           c.Mail.FromEmail,
		UnsubscribeSecret:      c.Push.UnsubscribeSecret,
		TestRecipient:          c.Push.TestRecipient,
		MaxArticlesPerEmail:    c.Push.MaxArticlesPerEmail,
		NewContentEmailEnabled: c.Push.NewContentEmailEnabled,
		BatchInterval:          time.Duration(c.Push.PollIntervalSeconds) * time.Second,
		SendConcurrency:        c.Push.SendConcurrency,
		MaxDeliveryFailures:    c.Push.MaxDeliveryFailures,
		FailureWindow:          time.Duration(c.Push.FailureWindowHours) * time.Hour,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 把僵死的 processing 事件复位（worker 上次被 kill 留下的）
	if n, err := pushRepo.ResetProcessingEvents(ctx, time.Now().Add(-30*time.Minute)); err != nil {
		logx.Errorf("复位僵死事件失败: %v", err)
	} else if n > 0 {
		logx.Infof("复位 %d 条僵死事件", n)
	}

	interval := time.Duration(c.Push.PollIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 30 * time.Second
	}

	logx.Infof("push-worker 启动：轮询间隔 %s，单轮批量 %d", interval, c.Push.BatchSize)

	if *once {
		runOnce(ctx, pushRepo, pushService, c.Push.BatchSize)
		return
	}

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			runOnce(ctx, pushRepo, pushService, c.Push.BatchSize)
		case <-quit:
			logx.Info("push-worker 收到退出信号，停止")
			return
		case <-ctx.Done():
			return
		}
	}
}

// maxEventAttempts 单条发布事件最多重试几次（超过就不再重试）
const maxEventAttempts = 3

// runOnce 跑一轮：领事件 → 逐条投递。
//
// 单条事件失败只标记该事件失败并继续处理下一条 ——
// 一篇文章的推送失败绝不能影响其他文章，更不能影响采集入库。
func runOnce(ctx context.Context, pushRepo *repository.PushRepository, pushService *service.PushService, batchSize int) {
	if batchSize <= 0 {
		batchSize = 100
	}

	// 预演模式：只读地列事件，不抢占（抢占会改库状态，预演不能改）。
	var events []models.ArticlePublishEvent
	if pushService.IsDryRun() {
		var err error
		events, err = pushRepo.PendingEvents(ctx, models.PushChannelNewContent, batchSize)
		if err != nil {
			logx.Errorf("列出发布事件失败: %v", err)
			return
		}
	} else {
		var err error
		events, err = pushRepo.ClaimPendingEvents(ctx, models.PushChannelNewContent, batchSize)
		if err != nil {
			logx.Errorf("领取发布事件失败: %v", err)
			return
		}
	}
	if len(events) > 0 {
		logx.Infof("本轮领取到 %d 条发布事件", len(events))
	}

	for _, event := range events {
		if err := pushService.HandlePublishEvent(ctx, event); err != nil {
			logx.Errorf("处理发布事件失败（event_id=%d article_id=%d）: %v",
				event.ID, event.ArticleID, err)
			// 标记失败；attempts 在领取时已 +1，没超过上限就退回 pending 下一轮重试
			// （超过 3 次就不再重试，避免僵尸重试刷屏）
			retryable := event.Attempts < maxEventAttempts
			if err := pushRepo.MarkEventFailed(ctx, event.ID, err.Error(), retryable); err != nil {
				logx.Errorf("标记发布事件失败状态出错（event_id=%d）: %v", event.ID, err)
			}
			continue
		}
	}

	// 补发：把「超出每小时配额、当时发不出去」的篇目合并成一封汇总邮件。
	//
	// ⚠️ 即时邮件通道已停用（Push.NewContentEmailEnabled 默认 false）——
	// 邮件只走每日汇总（cmd/daily-digest）。
	// 这里保留调用是为了回退时（开关翻成 true）行为不用改；
	// 开关关着时 FlushOverflow 直接返回 0，不会发信。
	if sent, err := pushService.FlushOverflow(ctx); err != nil {
		logx.Errorf("补发即时邮件失败: %v", err)
	} else if sent > 0 {
		logx.Infof("补发即时邮件：%d 个用户", sent)
	}
}

// initLog 初始化日志
func initLog(c WorkerConf) {
	if c.Log.Mode == "file" {
		logx.MustSetup(logx.LogConf{
			Mode:     c.Log.Mode,
			Path:     c.Log.Path,
			Level:    c.Log.Level,
			Encoding: c.Log.Encoding,
		})
		return
	}
	logx.MustSetup(logx.LogConf{
		Mode:  c.Log.Mode,
		Level: c.Log.Level,
	})
}
