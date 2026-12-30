// daily-digest 每日汇总邮件的一次性任务。
//
// owner 2026-12-30 指示：「每天最多发一封邮件，前一天的即可，不能一直发」。
// 原来的即时通道按小时桶发信，一天最多 24 封 —— 就是要改掉的那个行为。
// 现在邮件只走这一个通道：每天一封，内容是前一天入库的文章。
//
// 用法：
//
//	daily-digest -f etc/daily-digest.yaml                  # 发昨天的汇总（默认）
//	daily-digest -f etc/daily-digest.yaml --dry-run       # 只选文+渲染，不发信
//	daily-digest -f etc/daily-digest.yaml --period 2026-12-29  # 指定内容日（补发/重跑）
//	daily-digest -f etc/daily-digest.yaml --limit 20       # 单封最多几篇（默认读配置）
//
// 时间窗：内容日 00:00 ~ 次日 00:00（Asia/Shanghai），按 articles.created_at 选。
//
// 幂等：email_deliveries 的唯一键 uk_delivery(user_id, channel, period)，
// channel='daily_digest'，period=内容日（如 2026-12-29）。
// 抢不到行说明这个用户这一期已经发过了 → 跳过。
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

// DigestConf daily-digest 的配置。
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
		// DailyDigestEnabled 每日汇总总开关。关掉即停止投递，但保留代码与数据。
		DailyDigestEnabled bool   `json:",default=true"`
		SiteName           string `json:",optional"`
		// BaseURL 对外可访问的站点根地址
		BaseURL string `json:",default=http://1.15.230.107"`
		// SupportEmail 发件人 / 联系邮箱
		SupportEmail string `json:",optional"`
		// UnsubscribeSecret 退订 token 的签名密钥（必填）
		UnsubscribeSecret string `json:",optional"`
		// TestRecipient 测试收件人重定向（空 = 不重定向，行为完全不变）
		// 非空时所有推送邮件都寄到这个地址，投递记录仍按 user_id 归属。
		TestRecipient string `json:",optional"`
		// MaxArticlesPerDailyEmail 单封最多几篇（超出部分在邮件末尾注明「另有 X 篇未列出」）
		MaxArticlesPerDailyEmail int `json:",default=50"`
		// ExcludeLegacyUnsubscribes 是否把老邮件渠道（new_content / weekly_digest /
		// system_update）的退订记录也算作退订。
		// 默认 false —— 严格按 daily_digest / all 判定，与「daily_digest 缺失时
		// 回退到 weekly_digest」的语义一致。
		// 置成 true 更保守：任何渠道退订过的人都不再收每日汇总（合规上更保险，
		// 代价是可能漏发给只退订过老渠道的人）。
		ExcludeLegacyUnsubscribes bool `json:",default=false"`
		// IncludeNewContentSubscribers 是否把「只勾了 new_content、没勾过 weekly_digest」
		// 的老用户也算进每日汇总收件人。
		// 默认 false —— new_content 现在只控制站内通知，不该因为它开着就发邮件。
		// 置成 true 可避免这批人彻底收不到任何邮件。
		IncludeNewContentSubscribers bool `json:",default=false"`
	}
	Log struct {
		Mode     string `json:",default=console"`
		Path     string `json:",optional"`
		Level    string `json:",default=info"`
		Encoding string `json:",default=plain"`
	}
}

var configFile = flag.String("f", "apps/daily-digest/etc/daily-digest.yaml", "配置文件路径")
var dryRun = flag.Bool("dry-run", false, "只选文 + 渲染，不真的发信")
var period = flag.String("period", "", "指定内容日（日期串，如 2026-12-29）；默认发昨天")
var limit = flag.Int("limit", 0, "单封最多几篇文章；0 表示用配置里的值")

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
	if !c.Push.DailyDigestEnabled {
		logx.Info("Push.DailyDigestEnabled=false，每日汇总任务不投递")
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
		Enabled:           true,
		SiteName:          c.Push.SiteName,
		BaseURL:           c.Push.BaseURL,
		SupportEmail:      c.Mail.FromEmail,
		UnsubscribeSecret: c.Push.UnsubscribeSecret,
		TestRecipient:     c.Push.TestRecipient,
		// 即时邮件通道已停用：邮件只走每日汇总。
		NewContentEmailEnabled: false,
	})

	digestService := service.NewDailyDigestService(pushService, pushRepo, userRepo, articleRepo)
	digestService.SetExcludeLegacyUnsubscribes(c.Push.ExcludeLegacyUnsubscribes)
	digestService.SetIncludeNewContentSubscribers(c.Push.IncludeNewContentSubscribers)

	// 内容日：默认发「昨天」——
	// 每天 09:00 跑的时候，要发的是昨天 00:00 ~ 今天 00:00 入库的文章。
	now := time.Now().In(service.PushLocation())
	targetPeriod := *period
	if targetPeriod == "" {
		targetPeriod = service.PreviousDayPeriod(now)
	}

	start, end, err := service.DayWindow(targetPeriod)
	if err != nil {
		fmt.Fprintf(os.Stderr, "解析内容日失败: %v\n", err)
		os.Exit(1)
	}

	articleLimit := *limit
	if articleLimit <= 0 {
		articleLimit = c.Push.MaxArticlesPerDailyEmail
	}
	if articleLimit <= 0 {
		articleLimit = 50
	}

	logx.Infof("每日汇总任务：期=%s 窗口=[%s, %s) 上限=%d dry-run=%v",
		targetPeriod,
		start.Format("2006-01-02 15:04"),
		end.Format("2006-01-02 15:04"),
		articleLimit,
		*dryRun)

	result, err := digestService.Send(context.Background(), targetPeriod, articleLimit, *dryRun)
	if err != nil {
		fmt.Fprintf(os.Stderr, "每日汇总投递失败: %v\n", err)
		os.Exit(1)
	}

	logx.Infof("每日汇总完成：期=%s 列出文章=%d/%d 订阅用户=%d 发出=%d 跳过=%d 失败=%d",
		result.Period, result.ArticleCount, result.TotalArticleCount,
		result.Subscribers, result.Sent, result.Skipped, result.Failed)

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
