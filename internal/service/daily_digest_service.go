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

// DailyDigestService 每日汇总服务（每天最多一封，内容为前一天的文章）。
//
// owner 的要求（2026-12-30）：「每天最多发一封邮件，前一天的即可，不能一直发」。
// 之前的即时邮件按小时桶发，一天能发 24 封 —— 这就是要改掉的行为。
//
// 口径：
//   - 选文窗口 = [前一天 00:00, 当天 00:00)（Asia/Shanghai），按 articles.created_at 选。
//   - 收件人 = 开启 daily_digest 的用户（daily_digest 缺失时回退到 weekly_digest 的值）。
//   - 幂等 = email_deliveries 的 uk_delivery(user_id, channel='daily_digest', period=日期串)。
//     同一内容日重跑不会重发。
//   - 退订 = email_unsubscribes 里 scope='daily_digest'（或 'all'）的用户不发。
type DailyDigestService struct {
	pushService *PushService
	// pushRepo 只依赖下面这几个额度相关操作（抽成接口是为了单测能塞假实现，
	// 断言 dry-run 路径一次都不碰 email_deliveries）。
	pushRepo    digestDeliveryStore
	userRepo    repository.UserRepository
	articleRepo dailyDigestArticleSource
	// excludeLegacyUnsubscribes 是否把「老邮件渠道」的退订记录也算作退订。
	//
	// 老邮件渠道 = new_content（即时推送邮件）、weekly_digest（周报邮件）、system_update。
	// 这三个渠道现在都不发邮件了，但它们的退订记录还留在 email_unsubscribes 里。
	//
	// 默认 false —— 严格按渠道口径走：只有 scope='daily_digest'（或 'all'）
	// 才算退订每日汇总。这样「daily_digest 缺失时回退到 weekly_digest」的语义
	// 才真正成立 —— 否则一个在 new_content 渠道退订过的人会被静默挡在汇总之外，
	// 而他的 daily_digest 偏好明明是开着的。
	//
	// 置成 true 更保守：任何渠道退订过的人都不再收每日汇总。
	// 合规上更保险，代价是可能漏发给「只退订过老渠道、但没退订 daily_digest」的人。
	excludeLegacyUnsubscribes bool
	// includeNewContentSubscribers 是否把「只勾了 new_content、没勾过 weekly_digest」
	// 的老用户也算进每日汇总的收件人。
	//
	// 背景：改造前邮件由 new_content（按小时发）+ weekly_digest（按周发）两个开关控制。
	// 只勾了 new_content 的用户，按窄口径（只回退到 weekly_digest）会「彻底收不到邮件」。
	//
	// 默认 false —— new_content 现在只控制站内通知（邮件不再按它发），
	// 不该因为它开着就把人拉进邮件名单。
	// 置成 true 可以避免这批人彻底失联（但可能给「只想要站内通知」的人发邮件）。
	includeNewContentSubscribers bool
}

// dailyDigestArticleSource 每日汇总的选文来源（只读）。
type dailyDigestArticleSource interface {
	// GetCreatedBetween 取窗口内已发布文章（按 created_at 倒序，最多 limit 篇）
	GetCreatedBetween(ctx context.Context, start, end time.Time, limit int) ([]models.Article, error)
	// CountCreatedBetween 数窗口内已发布文章总数（用于「另有 X 篇未列出」）
	CountCreatedBetween(ctx context.Context, start, end time.Time) (int64, error)
}

// NewDailyDigestService 创建每日汇总服务实例
func NewDailyDigestService(
	pushService *PushService,
	pushRepo *repository.PushRepository,
	userRepo repository.UserRepository,
	articleRepo *repository.ArticleRepository,
) *DailyDigestService {
	return &DailyDigestService{
		pushService: pushService,
		pushRepo:    pushRepo,
		userRepo:    userRepo,
		articleRepo: articleRepo,
		// 默认 false —— 严格按渠道口径（daily_digest / all）判定退订，
		// 与「daily_digest 缺失回退到 weekly_digest」的语义保持一致。
		excludeLegacyUnsubscribes: false,
	}
}

// SetExcludeLegacyUnsubscribes 设置是否把老渠道（new_content / weekly_digest）
// 的退订记录也算作退订。
func (s *DailyDigestService) SetExcludeLegacyUnsubscribes(v bool) {
	s.excludeLegacyUnsubscribes = v
}

// SetIncludeNewContentSubscribers 设置是否把「只勾了 new_content」的老用户
// 也算进每日汇总的收件人。默认 false。
func (s *DailyDigestService) SetIncludeNewContentSubscribers(v bool) {
	s.includeNewContentSubscribers = v
}

// subscriberChannel 每日汇总用的收件人筛选渠道。
//
// 宽口径（includeNewContentSubscribers=true）走 daily_digest_legacy ——
// 它的回退链多带上 new_content。
func (s *DailyDigestService) subscriberChannel() string {
	if s.includeNewContentSubscribers {
		return "daily_digest_legacy"
	}
	return "daily_digest"
}

// isUnsubscribed 判断某用户是否已退订每日汇总邮件。
//
// 主口径：email_unsubscribes 里 scope='daily_digest'（或 'all'）→ 退订。
// （PushRepository.IsUnsubscribed 本身就把 'all' 算进去。）
//
// 另外：当 excludeLegacyUnsubscribes=true（默认）时，
// 老邮件渠道（new_content / weekly_digest / system_update）的退订记录
// 也算数 —— 显式点过退订的用户不该因为我们换了渠道又开始收邮件。
func (s *DailyDigestService) isUnsubscribed(ctx context.Context, userID string) (bool, error) {
	unsubscribed, err := s.pushRepo.IsUnsubscribed(ctx, userID, models.UnsubscribeScopeDailyDigest)
	if err != nil || unsubscribed || !s.excludeLegacyUnsubscribes {
		return unsubscribed, err
	}
	for _, scope := range legacyUnsubscribeScopes {
		u, err := s.pushRepo.IsUnsubscribed(ctx, userID, scope)
		if err != nil {
			return false, err
		}
		if u {
			return true, nil
		}
	}
	return false, nil
}

// legacyUnsubscribeScopes 老邮件渠道的退订 scope。
var legacyUnsubscribeScopes = []string{
	models.UnsubscribeScopeNewContent,
	models.UnsubscribeScopeWeeklyDigest,
	models.UnsubscribeScopeSystemUpdate,
}

// DailyDigestResult 一次每日汇总投递的结果统计
type DailyDigestResult struct {
	// Period 本期标识（内容日，如 2026-12-29）
	Period string
	// ArticleCount 本期实际列出的文章数
	ArticleCount int
	// TotalArticleCount 本期窗口内的文章总数（可能大于 ArticleCount）
	TotalArticleCount int
	// OmittedCount 因单封上限而未列出的文章数
	OmittedCount int
	// Subscribers 订阅用户数
	Subscribers int
	// Sent 成功发出的邮件数
	Sent int
	// Skipped 因幂等键已存在或已退订而跳过的用户数
	Skipped int
	// Failed 发送失败的邮件数
	Failed int
}

// DayWindow 算出某个内容日的时间窗 [start, end)。
//
// period 是一个日期字符串（如 "2026-12-29"），返回该日 00:00 到次日 00:00。
// 用 created_at（入库时间）做窗口 —— 见 ArticleRepository.GetCreatedBetween 的注释。
//
// 时区固定 Asia/Shanghai（+08:00）：跨天边界必须按用户感知的「昨天」来算，
// 不能按服务器时区（服务器可能是 UTC，那样「昨天」会整体错 8 小时）。
func DayWindow(period string) (start, end time.Time, err error) {
	day, err := time.ParseInLocation("2006-01-02", period, PushLocation())
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid period %q (want like 2026-12-29): %w", period, err)
	}
	start = day
	end = day.AddDate(0, 0, 1)
	return start, end, nil
}

// DayPeriod 某个时刻所在的「内容日」标识（东八区日期串）。
func DayPeriod(t time.Time) string {
	return t.In(PushLocation()).Format("2006-01-02")
}

// PreviousDayPeriod 上一内容日的期标识（跑任务时默认发「昨天」的内容）
func PreviousDayPeriod(now time.Time) string {
	return DayPeriod(now.AddDate(0, 0, -1))
}

// SelectArticles 选出本期要发的文章，以及窗口内的文章总数。
//
// 窗口按 created_at（入库时间），只取 status=1，按 created_at 倒序，最多 limit 篇。
// 一期不做职业筛选（与即时推送/周报一致）。
//
// 返回值：
//   - articles  实际列出的文章（最多 limit 篇）
//   - total     窗口内文章总数（用于算「另有 X 篇未列出」）
func (s *DailyDigestService) SelectArticles(ctx context.Context, period string, limit int) ([]models.Article, int64, error) {
	start, end, err := DayWindow(period)
	if err != nil {
		return nil, 0, err
	}
	articles, err := s.articleRepo.GetCreatedBetween(ctx, start, end, limit)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.articleRepo.CountCreatedBetween(ctx, start, end)
	if err != nil {
		// 数不出来不影响发信（只是少了「另有 X 篇」这句提示）
		logx.Errorf("[daily-digest] 统计窗口文章数失败（period=%s）: %v", period, err)
		total = int64(len(articles))
	}
	return articles, total, nil
}

// Send 给所有订阅用户发本期每日汇总。
//
// 幂等靠 email_deliveries 的唯一键 uk_delivery(user_id, channel, period)：
// 抢不到行的用户说明这一期已经发过了，跳过。
// 所以手工重跑、timer 补跑、误跑两次都不会重发。
//
// dryRun=true 时是纯只读预演：一个字节都不改库（连额度行都不碰），
// 只选文 + 统计 + 打印。
func (s *DailyDigestService) Send(ctx context.Context, period string, limit int, dryRun bool) (*DailyDigestResult, error) {
	result := &DailyDigestResult{Period: period}

	articles, total, err := s.SelectArticles(ctx, period, limit)
	if err != nil {
		return nil, err
	}
	result.ArticleCount = len(articles)
	result.TotalArticleCount = int(total)
	if total > int64(len(articles)) {
		result.OmittedCount = int(total) - len(articles)
	}

	subscribers, err := s.findSubscribers(ctx, s.subscriberChannel())
	if err != nil {
		return nil, err
	}
	result.Subscribers = len(subscribers)

	if len(articles) == 0 {
		logx.Infof("[daily-digest] 期 %s 没有新增文章，跳过", period)
		return result, nil
	}

	// 预演分支前置：dry-run 全程只读 —— 不抢额度行、不发信。
	if dryRun {
		s.dryRunReport(ctx, period, articles, subscribers, result)
		return result, nil
	}

	for _, user := range subscribers {
		unsubscribed, err := s.isUnsubscribed(ctx, user.ID)
		if err != nil {
			logx.Errorf("[daily-digest] 查退订状态失败（user_id=%s）: %v", user.ID, err)
			result.Failed++
			continue
		}
		if unsubscribed {
			result.Skipped++
			continue
		}

		delivery, created, err := s.pushRepo.TryCreateDelivery(ctx, user.ID, models.PushChannelDailyDigest, period)
		if err != nil {
			logx.Errorf("[daily-digest] 抢占投递额度失败（user_id=%s）: %v", user.ID, err)
			result.Failed++
			continue
		}
		if !created {
			// 这一期已经发过了 —— 幂等键命中，跳过
			result.Skipped++
			continue
		}

		if err := s.sendDailyDigest(ctx, user, articles, result.OmittedCount, delivery.ID); err != nil {
			s.pushRepo.MarkDeliveryFailed(ctx, delivery.ID, len(articles), err.Error())
			logx.Errorf("[daily-digest] 发信失败（user_id=%s）: %v", user.ID, err)
			result.Failed++
			continue
		}

		if err := s.pushRepo.MarkDeliverySent(ctx, delivery.ID, len(articles)); err != nil {
			logx.Errorf("[daily-digest] 标记投递成功失败（user_id=%s）: %v", user.ID, err)
		}
		result.Sent++
	}

	return result, nil
}

// dryRunReport 预演报告：只选文 + 统计 + 打印，一个字节都不改库。
func (s *DailyDigestService) dryRunReport(
	ctx context.Context,
	period string,
	articles []models.Article,
	subscribers []models.User,
	result *DailyDigestResult,
) {
	titles := make([]string, 0, len(articles))
	for i := range articles {
		titles = append(titles, articles[i].Title)
	}
	winStart, winEnd, _ := DayWindow(period)
	logx.Infof("[daily-digest] [dry-run] 期=%s 窗口=[%s, %s) 选中 %d 篇（共 %d 篇）：%v",
		period,
		winStart.Format("2006-01-02 15:04"),
		winEnd.Format("2006-01-02 15:04"),
		len(articles),
		result.TotalArticleCount,
		titles)

	wouldSend := 0
	for _, user := range subscribers {
		unsubscribed, err := s.isUnsubscribed(ctx, user.ID)
		if err != nil {
			logx.Errorf("[daily-digest] 查退订状态失败（user_id=%s）: %v", user.ID, err)
			result.Failed++
			continue
		}
		if unsubscribed {
			result.Skipped++
			continue
		}

		// 只读地看这一期是否已经发过（正式路径靠 TryCreateDelivery 的唯一键裁决，
		// 预演不抢行，所以这里改成只读的 SELECT）。
		delivered, err := s.pushRepo.DeliveryExists(ctx, user.ID, models.PushChannelDailyDigest, period)
		if err != nil {
			logx.Errorf("[daily-digest] 查本期投递记录失败（user_id=%s）: %v", user.ID, err)
			result.Failed++
			continue
		}
		if delivered {
			result.Skipped++
			continue
		}

		wouldSend++
		result.Sent++
		logx.Infof("[daily-digest] [dry-run] user=%s email=%s 篇数=%d", user.ID, user.Email, len(articles))
	}
	logx.Infof("[daily-digest] [dry-run] 本该发 %d 封（未写库、未发信）", wouldSend)
}

// sendDailyDigest 渲染并发送一封每日汇总
func (s *DailyDigestService) sendDailyDigest(
	ctx context.Context,
	user models.User,
	articles []models.Article,
	omittedCount int,
	deliveryID uint,
) error {
	msg, err := s.buildDailyDigestMessage(user, articles, omittedCount)
	if err != nil {
		return err
	}
	return mailutil.SendEmail(s.pushService.smtpConfig, msg)
}

// buildDailyDigestMessage 渲染一封每日汇总邮件（不发送）。
//
// 单独拆出来是为了让「邮件正文里到底有什么」可以被单测直接断言 ——
// 开发模式（无 SMTP）下 SendEmail 只打印收件人与主题，正文看不到。
func (s *DailyDigestService) buildDailyDigestMessage(
	user models.User,
	articles []models.Article,
	omittedCount int,
) (*mailutil.EmailMessage, error) {
	digestArticles := make([]mailutil.DigestArticle, 0, len(articles))
	for i := range articles {
		digestArticles = append(digestArticles, mailutil.DigestArticle{
			Title:       articles[i].Title,
			Summary:     articles[i].Summary,
			URL:         s.pushService.ArticleURL(int64(articles[i].ID)),
			AccessLevel: articles[i].AccessLevel,
		})
	}

	unsubscribeURL, err := s.pushService.UnsubscribeURL(user.ID, user.Email, models.UnsubscribeScopeDailyDigest)
	if err != nil {
		return nil, err
	}

	// 超出单封上限的部分要在末尾注明「另有 X 篇未列出」，
	// 否则用户会以为平台只更新了这么多文章。
	extraNote := ""
	if omittedCount > 0 {
		extraNote = fmt.Sprintf("另有 %d 篇文章未列出，可前往站内查看全部更新。", omittedCount)
	}

	subject, htmlBody, textBody := mailutil.ArticleDigestTemplate(digestArticles, mailutil.DigestOptions{
		SiteName:       s.pushService.cfg.SiteName,
		ArticleURL:     s.pushService.cfg.BaseURL,
		UnsubscribeURL: unsubscribeURL,
		SupportEmail:   s.pushService.cfg.SupportEmail,
		IsSummary:      true,
		SubjectPrefix:  fmt.Sprintf("%s 每日汇总", s.pushService.cfg.SiteName),
		ExtraNote:      extraNote,
	})

	headers := map[string]string{
		"List-Unsubscribe":         fmt.Sprintf("<%s>", unsubscribeURL),
		"List-Unsubscribe-Post":    "List-Unsubscribe=One-Click",
		"Auto-Submitted":           "auto-generated",
		"X-Auto-Response-Suppress": "All",
	}

	return &mailutil.EmailMessage{
		To:           s.pushService.RecipientAddress(user.Email),
		Subject:      subject,
		HTMLBody:     htmlBody,
		TextBody:     textBody,
		ExtraHeaders: headers,
	}, nil
}

// findSubscribers 找出开启了 daily_digest 开关的用户（分页扫）
func (s *DailyDigestService) findSubscribers(ctx context.Context, channel string) ([]models.User, error) {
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
