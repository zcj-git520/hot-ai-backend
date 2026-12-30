// weekly-digest 每周汇总邮件（周报）的一次性任务。
//
// 兑现前端对外承诺的「订阅周报 · 每周一 09:00 送达」：
// 每周一 09:00（Asia/Shanghai）由 systemd timer 拉起本命令，
// 汇总「上周一 00:00 ~ 本周一 00:00 入库的新文章」发一封周报。
//
// 用法：
//
//	weekly-digest -f etc/weekly-digest.yaml                  # 发上一期的周报
//	weekly-digest -f etc/weekly-digest.yaml --dry-run       # 只选文+渲染，不发信
//	weekly-digest -f etc/weekly-digest.yaml --period 2026-W36  # 指定期（补发/重跑）
//	weekly-digest -f etc/weekly-digest.yaml --limit 20       # 单期最多几篇
//
// 幂等：email_deliveries 的唯一键 uk_delivery(user_id, channel, period)。
// 抢不到行说明这一期给这个人已经发过了 → 跳过。
// 所以 timer 补跑、手工重跑、误跑两次都不会重发。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hot-ai-backend/internal/database"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/utils/mailutil"
)

// DigestConf weekly-digest 的配置。
type DigestConf struct {
	Name       string `json:",optional"`
	DataSource struct {
		MySQL struct {
			DSN string `json:",optional"`
		}
	}
	// Mail SMTP 配置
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
		Enabled bool `json:",default=true"`
		// WeeklyDigestEnabled 周报投递开关。
		//
		// 默认 false —— owner 2026-12-30 指示「每天最多发一封邮件」，
		// 每日汇总（cmd/daily-digest）已覆盖周报的作用，周报不再发信。
		// 代码与表都保留（回退用），运维同时要停掉 aihot-weekly-digest.timer。
		WeeklyDigestEnabled bool   `json:",default=false"`
		SiteName            string `json:",optional"`
		// BaseURL 对外可访问的站点根地址
		BaseURL string `json:",default=http://1.15.230.107"`
		// SupportEmail 发件人 / 联系邮箱
		SupportEmail string `json:",optional"`
		// UnsubscribeSecret 退订 token 的签名密钥（必填）
		UnsubscribeSecret string `json:",optional"`
		// TestRecipient 测试收件人重定向（空 = 不重定向，行为完全不变）
		// 非空时所有推送邮件都寄到这个地址，投递记录仍按 user_id 归属。
		TestRecipient string `json:",optional"`
		// MaxArticlesPerEmail 单期最多几篇
		MaxArticlesPerEmail int `json:",default=10"`
	}
	Log struct {
		Mode     string `json:",default=console"`
		Path     string `json:",optional"`
		Level    string `json:",default=info"`
		Encoding string `json:",default=plain"`
	}
}

var configFile = flag.String("f", "apps/weekly-digest/etc/weekly-digest.yaml", "配置文件路径")
var dryRun = flag.Bool("dry-run", false, "只选文 + 渲染，不真的发信")
var period = flag.String("period", "", "指定期（ISO 周编号，如 2026-W36）；默认发上一期")
var limit = flag.Int("limit", 0, "单期最多几篇文章；0 表示用配置里的值")

func main() {
	flag.Parse()

	var c DigestConf
	if err := conf.Load(*configFile, &c); err != nil {
		fmt.Fprintf(os.Stderr, "load config error: %v\n", err)
		os.Exit(1)
	}

	initLog(c)

	// 站点名/发件人名兜底（理由同 push-worker：struct tag 里带空格的 default 会让 go vet 报警告）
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
		logx.Info("Push.Enabled=false，周报任务不投递")
		return
	}
	// 周报已停用（owner 2026-12-30：每天最多发一封邮件，每日汇总已覆盖）。
	// 代码与表保留 —— 回退时把这个开关打开即可。
	if !c.Push.WeeklyDigestEnabled {
		logx.Info("Push.WeeklyDigestEnabled=false，周报不再发信（每日汇总 cmd/daily-digest 负责）")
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
		Enabled:             c.Push.Enabled,
		SiteName:            c.Push.SiteName,
		BaseURL:             c.Push.BaseURL,
		SupportEmail:        c.Mail.FromEmail,
		UnsubscribeSecret:   c.Push.UnsubscribeSecret,
		TestRecipient:       c.Push.TestRecipient,
		MaxArticlesPerEmail: c.Push.MaxArticlesPerEmail,
	})

	digestService := service.NewWeeklyDigestService(pushService, pushRepo, userRepo, articleRepo)

	// 期号：默认发「上一期」——
	// 每周一 09:00 跑的时候，要发的是上周一 00:00 ~ 本周一 00:00 入库的文章。
	now := time.Now().In(service.PushLocation())
	targetPeriod := *period
	if targetPeriod == "" {
		targetPeriod = service.PreviousPeriod(now)
	}

	start, end, err := service.WeekWindow(targetPeriod)
	if err != nil {
		fmt.Fprintf(os.Stderr, "解析期号失败: %v\n", err)
		os.Exit(1)
	}

	articleLimit := *limit
	if articleLimit <= 0 {
		articleLimit = c.Push.MaxArticlesPerEmail
	}

	logx.Infof("周报任务：期=%s 窗口=[%s, %s) 上限=%d dry-run=%v",
		targetPeriod,
		start.Format("2006-01-02 15:04"),
		end.Format("2006-01-02 15:04"),
		articleLimit,
		*dryRun)

	result, err := digestService.Send(context.Background(), targetPeriod, articleLimit, *dryRun)
	if err != nil {
		fmt.Fprintf(os.Stderr, "周报投递失败: %v\n", err)
		os.Exit(1)
	}

	logx.Infof("周报完成：期=%s 选中文章=%d 订阅用户=%d 发出=%d 跳过=%d 失败=%d",
		result.Period, result.ArticleCount, result.Subscribers, result.Sent, result.Skipped, result.Failed)

	if result.Failed > 0 {
		// 有失败就让退出码非 0，方便 systemd 看到异常
		os.Exit(1)
	}
}

// initLog 初始化日志
func initLog(c DigestConf) {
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
