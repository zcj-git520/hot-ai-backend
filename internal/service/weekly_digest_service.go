package service

import (
	"context"
	"fmt"
	"time"

	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/utils/mailutil"

	"github.com/zeromicro/go-zero/core/logx"
)

// WeeklyDigestService 周报服务（每周一 09:00 汇总上周新文章发一封）。
//
// 兑现前端对外承诺的「订阅周报 · 每周一 09:00 送达」。
type WeeklyDigestService struct {
	pushService *PushService
	// pushRepo 只依赖下面这几个额度相关操作（抽成接口是为了单测能塞假实现，
	// 断言 dry-run 路径一次都不碰 email_deliveries）。
	pushRepo    digestDeliveryStore
	userRepo    repository.UserRepository
	articleRepo digestArticleSource
}

// digestDeliveryStore 周报用到的「投递额度」相关操作（表 email_deliveries）。
//
// 抽成接口的唯一目的：让单测能用假实现记录调用次数，
// 从而证明 dry-run 分支一次都没抢过额度行（TryCreateDelivery/MarkDelivery*）。
// *repository.PushRepository 天然满足这个接口。
type digestDeliveryStore interface {
	// IsUnsubscribed 查退订（只读）
	IsUnsubscribed(ctx context.Context, userID, scope string) (bool, error)
	// DeliveryExists 只读地判断该用户该渠道该期是否已有投递行（只读）
	DeliveryExists(ctx context.Context, userID, channel, period string) (bool, error)
	// TryCreateDelivery 抢本期额度行（写库）
	TryCreateDelivery(ctx context.Context, userID, channel, period string) (*models.EmailDelivery, bool, error)
	// MarkDeliverySent / MarkDeliveryFailed 标记投递结果（写库）
	MarkDeliverySent(ctx context.Context, id uint, articleCount int) error
	MarkDeliveryFailed(ctx context.Context, id uint, articleCount int, lastErr string) error
}

// digestArticleSource 周报的选文来源（只读）。
type digestArticleSource interface {
	GetCreatedBetween(ctx context.Context, start, end time.Time, limit int) ([]models.Article, error)
}

// NewWeeklyDigestService 创建周报服务实例
func NewWeeklyDigestService(
	pushService *PushService,
	pushRepo *repository.PushRepository,
	userRepo repository.UserRepository,
	articleRepo *repository.ArticleRepository,
) *WeeklyDigestService {
	return &WeeklyDigestService{
		pushService: pushService,
		pushRepo:    pushRepo,
		userRepo:    userRepo,
		articleRepo: articleRepo,
	}
}

// WeeklyDigestResult 一次周报投递的结果统计
type WeeklyDigestResult struct {
	// Period 本期标识（如 2026-W36）
	Period string
	// ArticleCount 本期选中的文章数
	ArticleCount int
	// Subscribers 订阅用户数
	Subscribers int
	// Sent 成功发出的邮件数
	Sent int
	// Skipped 因幂等键已存在而跳过的用户数
	Skipped int
	// Failed 发送失败的邮件数
	Failed int
}

// WeekWindow 算出某期周报的时间窗 [start, end)。
//
// period 是一个 ISO 周编号（如 "2026-W36"），返回该周周一 00:00 到下周一 00:00。
// 用 created_at（入库时间）做窗口，而不是 published_at —— 见
// ArticleRepository.GetCreatedBetween 的注释。
//
// ISO 8601 的定义：包含该年 1 月 4 日的那一周是第 1 周，且每周从周一开始。
// 反推第 N 周的周一：先算 1 月 4 日所在周的周一（第 1 周的周一），
// 再加 7*(N-1) 天。
func WeekWindow(period string) (start, end time.Time, err error) {
	year, week, err := parseISOPeriod(period)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}

	// 1 月 4 日必定落在第 1 周内
	jan4 := time.Date(year, time.January, 4, 0, 0, 0, 0, PushLocation())
	// 该周的周一：weekday() 里 Sunday=0，要换算成「距周一的偏移」
	offsetFromMonday := (int(jan4.Weekday()) + 6) % 7
	week1Monday := jan4.AddDate(0, 0, -offsetFromMonday)

	start = week1Monday.AddDate(0, 0, 7*(week-1))
	end = start.AddDate(0, 0, 7)
	return start, end, nil
}

// PushLocation 推送用的时区（Asia/Shanghai）。
//
// 用固定 +08:00 偏移而不是 time.LoadLocation("Asia/Shanghai")：
// 后者依赖系统 tzdata，在精简的容器/静态编译环境里可能加载失败，
// 静默退化成 UTC 会让「每周一 09:00」的窗口整体错 8 小时。
func PushLocation() *time.Location {
	return time.FixedZone("CST", 8*3600)
}

// parseISOPeriod 解析 "2026-W36" 形式的期标识
func parseISOPeriod(period string) (year, week int, err error) {
	var y, w int
	if _, err := fmt.Sscanf(period, "%d-W%d", &y, &w); err != nil {
		return 0, 0, fmt.Errorf("invalid period %q (want like 2026-W36): %w", period, err)
	}
	if w < 1 || w > 53 || y < 2000 || y > 2999 {
		return 0, 0, fmt.Errorf("invalid period %q", period)
	}
	return y, w, nil
}

// CurrentPeriod 当前所在的 ISO 周期标识
func CurrentPeriod(now time.Time) string {
	return ISOWeekPeriod(now)
}

// PreviousPeriod 上一期的期标识（周一跑的是「上周」的内容）
func PreviousPeriod(now time.Time) string {
	// 往前推 7 天再取 ISO 周 —— 注意用 ISOWeek() 而不是自己减周数，
	// 因为 ISO 周年与日历年在年末可能不一致。
	return ISOWeekPeriod(now.AddDate(0, 0, -7))
}

// SelectArticles 选出本期周报要发的文章。
//
// 窗口按 created_at（入库时间），只取 status=1，按 created_at 倒序，
// 最多 limit 篇。一期不做职业筛选（与即时推送一致）。
func (s *WeeklyDigestService) SelectArticles(ctx context.Context, period string, limit int) ([]models.Article, error) {
	start, end, err := WeekWindow(period)
	if err != nil {
		return nil, err
	}
	return s.articleRepo.GetCreatedBetween(ctx, start, end, limit)
}

// Send 给所有订阅用户发本期周报。
//
// 幂等靠 email_deliveries 的唯一键 uk_delivery(user_id, channel, period)：
// 抢不到行的用户说明这一期已经发过了，跳过。
// 所以手工重跑、timer 补跑、误跑两次都不会重发。
//
// dryRun=true 时是纯只读预演：一个字节都不改库（连额度行都不碰），
// 只选文 + 统计 + 打印。详见 dryRunReport。
func (s *WeeklyDigestService) Send(ctx context.Context, period string, limit int, dryRun bool) (*WeeklyDigestResult, error) {
	result := &WeeklyDigestResult{Period: period}

	articles, err := s.SelectArticles(ctx, period, limit)
	if err != nil {
		return nil, err
	}
	result.ArticleCount = len(articles)

	subscribers, err := s.findSubscribers(ctx, "weekly_digest")
	if err != nil {
		return nil, err
	}
	result.Subscribers = len(subscribers)

	if len(articles) == 0 {
		logx.Infof("[weekly-digest] 期 %s 没有新增文章，跳过", period)
		return result, nil
	}

	// 预演分支前置：dry-run 全程只读 —— 只选文 + 统计 + 打印，
	// 不抢 email_deliveries 额度行、不写 article_digest_items、不发信。
	//
	// 为什么必须前置：额度行是「这一期给这个人发过没有」的幂等凭据
	//（唯一键 uk_delivery(user_id, channel, period)）。
	// 之前 dry-run 是「先抢一行额度 → 打印 → 再把行删掉」，
	// 严格说不是纯只读：库里留有短暂写痕迹（额度行被别的事务撞上时还可能删不掉），
	// 正式跑的时候 uk_delivery 命中幂等键，整期直接被跳过（用户一封都收不到）。
	if dryRun {
		s.dryRunReport(ctx, period, articles, subscribers, result)
		return result, nil
	}

	for _, user := range subscribers {
		unsubscribed, err := s.pushRepo.IsUnsubscribed(ctx, user.ID, models.UnsubscribeScopeWeeklyDigest)
		if err != nil {
			logx.Errorf("[weekly-digest] 查退订状态失败（user_id=%s）: %v", user.ID, err)
			result.Failed++
			continue
		}
		if unsubscribed {
			result.Skipped++
			continue
		}

		delivery, created, err := s.pushRepo.TryCreateDelivery(ctx, user.ID, models.PushChannelWeeklyDigest, period)
		if err != nil {
			logx.Errorf("[weekly-digest] 抢占投递额度失败（user_id=%s）: %v", user.ID, err)
			result.Failed++
			continue
		}
		if !created {
			// 这一期已经发过了 —— 幂等键命中，跳过
			result.Skipped++
			continue
		}

		if err := s.sendWeeklyDigest(ctx, user, articles, delivery.ID); err != nil {
			s.pushRepo.MarkDeliveryFailed(ctx, delivery.ID, len(articles), err.Error())
			logx.Errorf("[weekly-digest] 发信失败（user_id=%s）: %v", user.ID, err)
			result.Failed++
			continue
		}

		if err := s.pushRepo.MarkDeliverySent(ctx, delivery.ID, len(articles)); err != nil {
			logx.Errorf("[weekly-digest] 标记投递成功失败（user_id=%s）: %v", user.ID, err)
		}
		result.Sent++
	}

	return result, nil
}

// dryRunReport 预演报告：只选文 + 统计 + 打印，一个字节都不改库。
//
// 只读的内容：选文（articles）、订阅用户（users）、退订状态（email_unsubscribes）、
// 本期是否已投递过（email_deliveries，只 SELECT 不 INSERT）。
//
// 绝不碰：email_deliveries 的额度行（不抢不删）、article_digest_items（不写明细）、
// 邮件队列、用户退订表。
//
// 输出与正式路径保持同样的形状（期号 / 时间窗 / 选中篇数 / 每用户一行 / 篇数），
// 运维与测试的窗口脚本都按这个格式贴证据。
func (s *WeeklyDigestService) dryRunReport(
	ctx context.Context,
	period string,
	articles []models.Article,
	subscribers []models.User,
	result *WeeklyDigestResult,
) {
	// 所有用户收到的是同一份内容（同一期选文）
	titles := make([]string, 0, len(articles))
	for i := range articles {
		titles = append(titles, articles[i].Title)
	}
	winStart, winEnd, _ := WeekWindow(period)
	logx.Infof("[weekly-digest] [dry-run] 期=%s 窗口=[%s, %s) 选中 %d 篇：%v",
		period,
		winStart.Format("2006-01-02 15:04"),
		winEnd.Format("2006-01-02 15:04"),
		len(articles),
		titles)

	wouldSend := 0
	for _, user := range subscribers {
		unsubscribed, err := s.pushRepo.IsUnsubscribed(ctx, user.ID, models.UnsubscribeScopeWeeklyDigest)
		if err != nil {
			logx.Errorf("[weekly-digest] 查退订状态失败（user_id=%s）: %v", user.ID, err)
			result.Failed++
			continue
		}
		if unsubscribed {
			result.Skipped++
			continue
		}

		// 只读地看这一期是否已经发过（正式路径靠 TryCreateDelivery 的唯一键裁决，
		// 预演不抢行，所以这里改成只读的 SELECT）。
		delivered, err := s.pushRepo.DeliveryExists(ctx, user.ID, models.PushChannelWeeklyDigest, period)
		if err != nil {
			logx.Errorf("[weekly-digest] 查本期投递记录失败（user_id=%s）: %v", user.ID, err)
			result.Failed++
			continue
		}
		if delivered {
			result.Skipped++
			continue
		}

		wouldSend++
		result.Sent++
		logx.Infof("[weekly-digest] [dry-run] user=%s email=%s 篇数=%d", user.ID, user.Email, len(articles))
	}
	logx.Infof("[weekly-digest] [dry-run] 本该发 %d 封（未写库、未发信）", wouldSend)
}

// sendWeeklyDigest 渲染并发送一封周报
func (s *WeeklyDigestService) sendWeeklyDigest(
	ctx context.Context,
	user models.User,
	articles []models.Article,
	deliveryID uint,
) error {
	digestArticles := make([]mailutil.DigestArticle, 0, len(articles))
	for i := range articles {
		digestArticles = append(digestArticles, mailutil.DigestArticle{
			Title:       articles[i].Title,
			Summary:     articles[i].Summary,
			URL:         s.pushService.ArticleURL(int64(articles[i].ID)),
			AccessLevel: articles[i].AccessLevel,
		})
	}

	unsubscribeURL, err := s.pushService.UnsubscribeURL(user.ID, user.Email, models.UnsubscribeScopeWeeklyDigest)
	if err != nil {
		return err
	}

	subject, htmlBody, textBody := mailutil.ArticleDigestTemplate(digestArticles, mailutil.DigestOptions{
		SiteName:       s.pushService.cfg.SiteName,
		ArticleURL:     s.pushService.cfg.BaseURL,
		UnsubscribeURL: unsubscribeURL,
		SupportEmail:   s.pushService.cfg.SupportEmail,
		IsSummary:      true,
	})

	headers := map[string]string{
		"List-Unsubscribe":         fmt.Sprintf("<%s>", unsubscribeURL),
		"List-Unsubscribe-Post":    "List-Unsubscribe=One-Click",
		"Auto-Submitted":           "auto-generated",
		"X-Auto-Response-Suppress": "All",
	}

	return mailutil.SendEmail(s.pushService.smtpConfig, &mailutil.EmailMessage{
		To:           s.pushService.RecipientAddress(user.Email),
		Subject:      subject,
		HTMLBody:     htmlBody,
		TextBody:     textBody,
		ExtraHeaders: headers,
	})
}

// findSubscribers 找出开启了 weekly_digest 开关的用户（分页扫）
func (s *WeeklyDigestService) findSubscribers(ctx context.Context, channel string) ([]models.User, error) {
	var (
		all   []models.User
		after string
	)
	for {
		batch, err := s.userRepo.FindSubscribers(ctx, channel, after, 500)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		all = append(all, batch...)
		after = batch[len(batch)-1].ID
		if len(batch) < 500 {
			break
		}
	}
	return all, nil
}
