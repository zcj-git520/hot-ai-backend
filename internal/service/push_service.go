package service

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"sync"
	"time"

	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/utils/mailutil"

	"github.com/zeromicro/go-zero/core/logx"
)

// PushConfig 推送配置。
type PushConfig struct {
	// Enabled 推送总开关。关掉即停止一切投递，但保留代码与数据。
	Enabled bool
	// DryRun 预演模式：只读 + 打日志，不写库、不发信。
	// 用来在生产上验证「这一轮会推给谁、推什么」，不发任何邮件。
	DryRun bool
	// SiteName 站点名（邮件抬头）
	SiteName string
	// BaseURL 对外可访问的站点根地址（如 http://1.15.230.107）。
	// 用于拼文章链接与退订链接的绝对 URL。
	BaseURL string
	// SupportEmail 发件人 / 联系邮箱（法规第十四条要求的拒绝继续接收的联系方式）
	SupportEmail string
	// TestRecipient 测试收件人重定向（默认空 = 不重定向）。
	//
	// 非空时，所有推送邮件的收件地址（To:）都用它，
	// 用来在验收时把邮件送进一个真实邮箱（qa 账号都是 .test 域，收不到）。
	//
	// 注意：只改收件地址，不改投递记录的归属 ——
	// email_deliveries 仍然按 user_id 记录（qa 用户的投递行还是 qa 用户、状态照常），
	// 退订链接也仍然按真实用户邮箱签发。
	// 留空时行为与之前完全一致。
	TestRecipient string
	// UnsubscribeSecret 退订 token 的签名密钥
	UnsubscribeSecret string
	// MaxArticlesPerEmail 单封邮件最多放几篇文章（超出部分进下一封）
	//
	// ⚠️ 即时邮件通道已停用（见 NewContentEmailEnabled），这个字段只在
	// 把开关翻回 true 时才生效。
	MaxArticlesPerEmail int
	// NewContentEmailEnabled 即时邮件（channel=new_content）开关。
	//
	// 默认 false —— owner 2026-12-30 指示「每天最多发一封邮件，前一天的即可，
	// 不能一直发」。原来的即时通道按小时桶发，一天最多 24 封。
	// 现在邮件只走每日汇总（cmd/daily-digest，channel=daily_digest）。
	//
	// 这个开关保留是为了随时能回退：翻成 true 就恢复旧行为
	// （代码与 article_digest_items 表都还在）。
	//
	// 关掉它不影响站内通知 —— 站内通知仍由 fanOut 实时写。
	NewContentEmailEnabled bool
	// BatchInterval 推送 worker 的轮询间隔
	BatchInterval time.Duration
	// SendConcurrency 并发发信数（单封 SMTP 往返 0.5~3 秒，串行会拖死 worker）
	SendConcurrency int
	// MaxDeliveryFailures 同一用户连续投递失败多少次后不再自动重试
	// （邮箱根本不存在时再重试也没用，只会刷日志）
	MaxDeliveryFailures int
	// FailureWindow 投递失败次数的统计窗口
	FailureWindow time.Duration
}

// PushService 推送服务。
//
// 职责：
//   - 即时推送（channel=new_content）：新文章发布后按「每用户每小时最多 1 封」
//     的口径聚合邮件，并把超出的文章合并进下一封。
//   - 周报（channel=weekly_digest）：每周一 09:00 汇总上周新文章发一封。
//   - 站内通知：新文章发布时给订阅用户写一条 notifications 行。
type PushService struct {
	pushRepo    *repository.PushRepository
	userRepo    repository.UserRepository
	articleRepo *repository.ArticleRepository
	notifRepo   *repository.NotificationRepository
	smtpConfig  *mailutil.SMTPConfig
	cfg         *PushConfig
}

// NewPushService 创建推送服务实例
func NewPushService(
	pushRepo *repository.PushRepository,
	userRepo repository.UserRepository,
	articleRepo *repository.ArticleRepository,
	notifRepo *repository.NotificationRepository,
	smtpConfig *mailutil.SMTPConfig,
	cfg *PushConfig,
) *PushService {
	return &PushService{
		pushRepo:    pushRepo,
		userRepo:    userRepo,
		articleRepo: articleRepo,
		notifRepo:   notifRepo,
		smtpConfig:  smtpConfig,
		cfg:         cfg,
	}
}

// SetSMTPConfig 设置 SMTP 配置
func (s *PushService) SetSMTPConfig(cfg *mailutil.SMTPConfig) {
	s.smtpConfig = cfg
}

// HourPeriod 当前所在的小时桶标识（如 2026-12-29T15）。
//
// 这是「同一用户每小时最多 1 封」的时间窗锚点：
// email_deliveries 的唯一键 uk_delivery(user_id, channel, period)
// 里 period 存的就是它 —— 同一用户同一渠道同一小时只会有一行。
//
// 用东八区计算（不是服务器本地时区）—— 服务器时区可能是 UTC，
// 那样算出来的「小时」跟用户感知的小时差 8 小时。
func HourPeriod(t time.Time) string {
	return t.In(PushLocation()).Format("2006-01-02T15")
}

// ISOWeekPeriod 当前所在的 ISO 周编号（如 2026-W52）。
//
// 周报的幂等锚点。注意 ISO 周年与日历年在年末可能不一致
// （比如 2027-01-01 可能属于 2026-W53），所以用 time.Time.ISOWeek()
// 拿到的 (年, 周) 二元组，不要自己算 % 52。
func ISOWeekPeriod(t time.Time) string {
	year, week := t.In(PushLocation()).ISOWeek()
	return fmt.Sprintf("%d-W%02d", year, week)
}

// UnsubscribeURL 拼某个用户的退订链接（免登录、token 自证身份）。
func (s *PushService) UnsubscribeURL(userID, email, scope string) (string, error) {
	token, err := mailutil.GenerateUnsubscribeToken(userID, email, scope, s.cfg.UnsubscribeSecret, mailutil.UnsubscribeTokenTTL)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/api/user/unsubscribe?token=%s", s.cfg.BaseURL, token), nil
}

// RecipientAddress 推送邮件的收件地址 —— 全站唯一入口。
//
// TestRecipient 为空（默认）→ 就是用户自己的邮箱，行为与之前完全一致。
// TestRecipient 非空 → 所有推送邮件都寄到这个地址（测试收件箱），
// 但投递记录仍然按 user_id 归属（email_deliveries 不变）。
//
// 退订链接不受影响：UnsubscribeURL 用的仍然是真实用户邮箱。
func (s *PushService) RecipientAddress(userEmail string) string {
	if s.cfg != nil && s.cfg.TestRecipient != "" {
		return s.cfg.TestRecipient
	}
	return userEmail
}

// ArticleURL 拼某篇文章的前端详情页链接
func (s *PushService) ArticleURL(articleID int64) string {
	return fmt.Sprintf("%s/articles/%d", s.cfg.BaseURL, articleID)
}

// HandlePublishEvent 处理一条发布事件（新文章）：
// 给所有订阅用户入队 + 写站内通知 + 尝试发信。
//
// 这是推送链路的唯一入口，由 outbox worker 调用。
// 单个用户失败不影响其他用户，也不影响文章本身（文章早就在库里了）。
func (s *PushService) HandlePublishEvent(ctx context.Context, event models.ArticlePublishEvent) error {
	if !s.cfg.Enabled {
		// 功能开关关掉：不投递，但把事件标记完成（避免无限重试）
		return s.pushRepo.MarkEventDone(ctx, event.ID)
	}

	// 预演模式：一个字节都不改库（连事件状态都不动）。
	if s.cfg.DryRun {
		return s.dryRunPublish(ctx, event)
	}

	article, err := s.articleRepo.GetByID(uint(event.ArticleID))
	if err != nil {
		return fmt.Errorf("load article %d: %w", event.ArticleID, err)
	}
	// 只推已发布的文章（status=1）。采集器入库即 status=1，
	// 但管理后台可能把文章下架，那就不该推。
	if article.Status != 1 {
		logx.Infof("[push] 文章 %d 状态为 %d，跳过推送", article.ID, article.Status)
		return s.pushRepo.MarkEventDone(ctx, event.ID)
	}

	// 站内通知 + 邮件入队：一次遍历订阅用户做完两件事
	// （分页扫订阅者是这里最贵的一步，不该扫两遍）。
	if err := s.fanOut(ctx, article); err != nil {
		return err
	}

	return s.pushRepo.MarkEventDone(ctx, event.ID)
}

// IsDryRun 当前是否处于预演模式（只读、不发信）
func (s *PushService) IsDryRun() bool {
	return s.cfg != nil && s.cfg.DryRun
}

// dryRunPublish 预演：打印这一篇会推给谁，不做任何写操作。
//
// dry-run 是零写入的（核实结论，2026-12-29）：
//   - 不碰 email_deliveries（不抢额度行）
//   - 不碰 article_digest_items（不写待发明细）
//   - 不写站内通知（notifications）
//   - 不改 article_publish_events 的状态
// 走的是 PendingEvents（只 SELECT）而不是 ClaimPendingEvents（会改库状态），
// 见 cmd/push-worker/main.go 的 runOnce。
//
// （对比：周报 weekly-digest 的 dry-run 之前是「先抢额度行再删掉」，
//  已于 2026-12-29 改成前置判断、预演完全不碰额度行 —— 见 weekly_digest_service.go。）
func (s *PushService) dryRunPublish(ctx context.Context, event models.ArticlePublishEvent) error {
	article, err := s.articleRepo.GetByID(uint(event.ArticleID))
	if err != nil {
		return fmt.Errorf("load article %d: %w", event.ArticleID, err)
	}
	if article.Status != 1 {
		logx.Infof("[push][dry-run] 文章 %d 状态为 %d，未发布，跳过", article.ID, article.Status)
		return nil
	}

	subscribers, err := s.findSubscribers(ctx, "new_content")
	if err != nil {
		return err
	}
	logx.Infof("[push][dry-run] 文章 %d《%s》→ 订阅用户 %d 人（不发信、不写通知、不改事件状态）",
		article.ID, article.Title, len(subscribers))
	return nil
}

// fanOut 把一篇文章分发给所有订阅用户：
//   - 写站内通知（每人一篇，靠 dedupe_key 去重）
//   - 邮件入队 + 发信（仅当 NewContentEmailEnabled=true 时；默认关闭）
//
// 即时邮件通道为什么默认关闭（2026-12-30，owner 指示）：
//
//	「每天最多发一封邮件，前一天的即可，不能一直发」
//
// 原来的即时通道按小时桶（HourPeriod）发信，一天最多 24 封 —— 就是「一直发」。
// 现在邮件只走每日汇总（cmd/daily-digest，channel=daily_digest），
// 每天一封、内容是前一天的文章。
//
// 站内通知不受影响：它本来就是实时的，不发邮件。
//
// article_digest_items 表与相关代码都保留（回退要用），
// 但开关关着时不再新增行。
func (s *PushService) fanOut(ctx context.Context, article *models.Article) error {
	subscribers, err := s.findSubscribers(ctx, "new_content")
	if err != nil {
		return err
	}

	actionURL := fmt.Sprintf("/articles/%d", article.ID)
	targetID := uint64(article.ID)

	// 本轮需要发信的用户（入队成功、且不是已退订的）。
	// 即时邮件关着时这个列表恒为空 —— 不入队、不发信。
	toDeliver := make([]models.User, 0, len(subscribers))

	for _, user := range subscribers {
		// 已退订的不再收
		unsubscribed, err := s.pushRepo.IsUnsubscribed(ctx, user.ID, models.UnsubscribeScopeNewContent)
		if err != nil {
			logx.Errorf("[push] 查退订状态失败（user_id=%s）: %v", user.ID, err)
			continue
		}
		if unsubscribed {
			continue
		}

		// ── 站内通知 ──
		// 去重靠 notifications.dedupe_key 的唯一约束（article:{article_id}:{user_id}），
		// 同一篇文章对同一用户永远只有一行。
		dedupeKey := models.NotificationDedupeKey(int64(article.ID), user.ID)
		notification := &models.Notification{
			UserID:           user.ID,
			Type:             models.NotificationTypeArticle,
			Title:            article.Title,
			Content:          article.Summary,
			ActionURL:        actionURL,
			ActionTargetID:   &targetID,
			ActionTargetType: models.NotificationTargetTypeArticle,
			DedupeKey:        &dedupeKey,
		}
		if _, err := s.notifRepo.Create(ctx, notification); err != nil {
			// 站内通知失败不影响邮件投递，也不影响文章本身
			logx.Errorf("[push] 写站内通知失败（user_id=%s article_id=%d）: %v", user.ID, article.ID, err)
		}

		// ── 邮件入队 ──
		// 即时邮件通道已停用：跳过入队与发信。
		// article_digest_items 表保留（回退要用），但不再新增行。
		if !s.newContentEmailEnabled() {
			continue
		}

		// 唯一键 uk_user_article 保证同一篇文章对同一用户只入队一次
		added, err := s.pushRepo.TryAddDigestItem(ctx, user.ID, int64(article.ID),
			stableRank(int64(article.ID), user.ID))
		if err != nil {
			logx.Errorf("[push] 入队失败（user_id=%s article_id=%d）: %v", user.ID, article.ID, err)
			continue
		}
		if !added {
			// 已经推过给这个用户了（去重命中）—— 这是设计要的行为
			continue
		}

		toDeliver = append(toDeliver, user)
	}

	// 发信并发进行：单封 SMTP 往返 0.5~3 秒，串行发会把 worker 拖死。
	// 采集器完全不受影响（这里跑在独立进程里）。
	s.deliverUsers(ctx, toDeliver)
	return nil
}

// newContentEmailEnabled 即时邮件通道是否启用（默认 false —— 邮件只走每日汇总）
func (s *PushService) newContentEmailEnabled() bool {
	return s.cfg != nil && s.cfg.NewContentEmailEnabled
}

// deliverUsers 并发给一批用户发信。
//
// 并发度由 PushConfig.SendConcurrency 控制（默认 5）。
// 单个用户失败只记日志，不影响其他人。
func (s *PushService) deliverUsers(ctx context.Context, users []models.User) {
	if len(users) == 0 {
		return
	}

	concurrency := s.cfg.SendConcurrency
	if concurrency <= 0 {
		concurrency = 5
	}

	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for _, user := range users {
		wg.Add(1)
		sem <- struct{}{}
		go func(u models.User) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := s.tryDeliverPending(ctx, u); err != nil {
				logx.Errorf("[push] 发信失败（user_id=%s）: %v", u.ID, err)
			}
		}(user)
	}

	wg.Wait()
}

// tryDeliverPending 尝试给某个用户发一封邮件。
//
// 口径：同一用户每小时最多 1 封。
//   - 抢占 email_deliveries(user_id, channel, period)，抢到 → 本小时额度归我们，
//     把待发条目取出来发一封。
//   - 抢不到 → 本小时已发过（或者别人抢到了），这些文章留在
//     article_digest_items 里（delivery_id IS NULL），
//     等下一个时间窗合并成一封汇总邮件发出。
func (s *PushService) tryDeliverPending(ctx context.Context, user models.User) error {
	// 即时邮件通道已停用：直接跳过，不抢额度行、不发信。
	// （回退时把 NewContentEmailEnabled 翻成 true 就恢复旧行为。）
	if !s.newContentEmailEnabled() {
		return nil
	}

	// 重试封顶：同一个用户在窗口内失败太多次就别再试了
	// （邮箱不存在这类问题重试也发不出去，只会刷日志）。
	if s.reachedFailureCap(ctx, user.ID) {
		logx.Errorf("[push] 用户 %s 连续投递失败次数已达上限，本轮不再重试（可让用户自行重新订阅）", user.ID)
		return nil
	}

	period := HourPeriod(time.Now())

	delivery, created, err := s.pushRepo.TryCreateDelivery(ctx, user.ID, models.PushChannelNewContent, period)
	if err != nil {
		return err
	}
	if !created {
		// 本小时配额已用完 —— 文章留在待发队列，等下一封汇总
		return nil
	}

	items, err := s.pushRepo.PendingDigestItems(ctx, user.ID, s.maxArticlesPerEmail())
	if err != nil {
		s.pushRepo.DeleteDelivery(ctx, delivery.ID)
		return err
	}
	if len(items) == 0 {
		// 没有待发内容 —— 把额度还回去。
		// ⚠️ 必须删掉这一行而不是标成 skipped：
		// 唯一键 uk_delivery(user_id, channel, period) 还在的话，
		// 这个用户这一整个小时就再也发不出邮件了（额度被白白吃掉）。
		return s.pushRepo.DeleteDelivery(ctx, delivery.ID)
	}

	// 先把条目绑定到这封投递记录，再发信。
	// 绑定是条件更新（只认领 delivery_id IS NULL 的），
	// 并发下两个 worker 抢同一批条目时，只有一个能领到 ——
	// 不会出现同一篇文章发两遍。
	itemIDs := make([]uint, 0, len(items))
	for _, it := range items {
		itemIDs = append(itemIDs, it.ID)
	}
	attached, err := s.pushRepo.AttachDigestItems(ctx, user.ID, delivery.ID, itemIDs)
	if err != nil {
		s.pushRepo.MarkDeliveryFailed(ctx, delivery.ID, 0, err.Error())
		return err
	}
	if len(attached) == 0 {
		// 条目都被别的 worker 领走了 —— 额度还回去
		return s.pushRepo.DeleteDelivery(ctx, delivery.ID)
	}

	// 按真正领到的条目取文章
	items, err = s.pendingItemsByIDs(ctx, user.ID, attached)
	if err != nil {
		s.pushRepo.MarkDeliveryFailed(ctx, delivery.ID, len(attached), err.Error())
		return err
	}

	articles, err := s.loadArticles(ctx, items)
	if err != nil {
		s.releaseAndFail(ctx, delivery.ID, len(items), err)
		return err
	}

	if err := s.sendDigestEmail(ctx, user, articles, delivery.ID); err != nil {
		// 发信失败：把条目释放回待发队列，下一个时间窗合并重发。
		// 不释放的话这些文章会被这封失败的投递记录「扣住」，用户永远收不到。
		s.releaseAndFail(ctx, delivery.ID, len(items), err)
		return err
	}

	return s.pushRepo.MarkDeliverySent(ctx, delivery.ID, len(items))
}

// releaseAndFail 标记投递失败并把条目释放回待发队列（供重试）。
func (s *PushService) releaseAndFail(ctx context.Context, deliveryID uint, count int, cause error) {
	// 即时邮件通道停用时不碰条目 —— 没有新入队的行，也不该动历史行。
	if !s.newContentEmailEnabled() {
		return
	}
	if err := s.pushRepo.ReleaseDigestItems(ctx, deliveryID); err != nil {
		logx.Errorf("[push] 释放待发条目失败（delivery_id=%d）: %v", deliveryID, err)
	}
	if err := s.pushRepo.MarkDeliveryFailed(ctx, deliveryID, count, cause.Error()); err != nil {
		logx.Errorf("[push] 标记投递失败失败（delivery_id=%d）: %v", deliveryID, err)
	}
}

// reachedFailureCap 判断这个用户的投递失败次数是否已达上限。
func (s *PushService) reachedFailureCap(ctx context.Context, userID string) bool {
	max := s.cfg.MaxDeliveryFailures
	if max <= 0 {
		max = 3
	}
	window := s.cfg.FailureWindow
	if window <= 0 {
		window = 24 * time.Hour
	}
	failed, err := s.pushRepo.CountFailedDeliveries(ctx, userID, models.PushChannelNewContent, time.Now().Add(-window))
	if err != nil {
		logx.Errorf("[push] 统计投递失败次数失败（user_id=%s）: %v", userID, err)
		return false
	}
	return failed >= int64(max)
}

// pendingItemsByIDs 按 ID 取条目（保持传入顺序）
func (s *PushService) pendingItemsByIDs(ctx context.Context, userID string, ids []uint) ([]models.ArticleDigestItem, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var items []models.ArticleDigestItem
	err := s.pushRepo.ItemsByIDs(ctx, userID, ids, &items)
	if err != nil {
		return nil, err
	}
	return items, nil
}

// sendDigestEmail 渲染并发送一封汇总邮件。
func (s *PushService) sendDigestEmail(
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
			URL:         s.ArticleURL(int64(articles[i].ID)),
			AccessLevel: articles[i].AccessLevel,
		})
	}

	unsubscribeURL, err := s.UnsubscribeURL(user.ID, user.Email, models.UnsubscribeScopeNewContent)
	if err != nil {
		return err
	}

	subject, htmlBody, textBody := mailutil.ArticleDigestTemplate(digestArticles, mailutil.DigestOptions{
		SiteName:       s.cfg.SiteName,
		ArticleURL:     s.cfg.BaseURL,
		UnsubscribeURL: unsubscribeURL,
		SupportEmail:   s.cfg.SupportEmail,
		IsSummary:      len(digestArticles) > 1,
	})

	// RFC 8058 一键退订：邮件头带 List-Unsubscribe 与 List-Unsubscribe-Post。
	// 邮件客户端（以及 Gmail）会据此显示「一键退订」按钮。
	headers := map[string]string{
		"List-Unsubscribe":         fmt.Sprintf("<%s>", unsubscribeURL),
		"List-Unsubscribe-Post":    "List-Unsubscribe=One-Click",
		"Auto-Submitted":           "auto-generated",
		"X-Auto-Response-Suppress": "All",
	}

	err = mailutil.SendEmail(s.smtpConfig, &mailutil.EmailMessage{
		To:           s.RecipientAddress(user.Email),
		Subject:      subject,
		HTMLBody:     htmlBody,
		TextBody:     textBody,
		ExtraHeaders: headers,
	})
	if err != nil {
		return err
	}
	return nil
}

// loadArticles 按条目顺序取文章
func (s *PushService) loadArticles(ctx context.Context, items []models.ArticleDigestItem) ([]models.Article, error) {
	articles := make([]models.Article, 0, len(items))
	for _, it := range items {
		article, err := s.articleRepo.GetByID(uint(it.ArticleID))
		if err != nil {
			return nil, fmt.Errorf("load article %d: %w", it.ArticleID, err)
		}
		articles = append(articles, *article)
	}
	return articles, nil
}

// FlushOverflow 把「超出每小时配额、当时发不出去」的待发条目合并成一封汇总邮件发出。
//
// 场景：某用户这一小时已经发过一封（配额用完），之后又来了 3 篇文章 ——
// 它们当时只能进待发队列（delivery_id IS NULL）。
// 到了下一个时间窗，额度重新可用，这 3 篇就该合并成一封发出去，
// 而不是各自发一封（那会突破「每小时最多 1 封」的口径）。
//
// 由 worker 周期性调用（而不是只在有新文章时调用）——
// 否则「发不出去」的文章要一直等到下一篇新文章出现才会被带走。
func (s *PushService) FlushOverflow(ctx context.Context) (int, error) {
	if !s.cfg.Enabled || s.cfg.DryRun {
		return 0, nil
	}
	// 即时邮件通道停用：没有待发条目要补发，也不该再发信。
	if !s.newContentEmailEnabled() {
		return 0, nil
	}

	userIDs, err := s.pushRepo.UsersWithPendingItems(ctx, 500)
	if err != nil {
		return 0, err
	}

	toDeliver := make([]models.User, 0, len(userIDs))
	for _, userID := range userIDs {
		user, err := s.userRepo.GetByID(ctx, userID)
		if err != nil || user == nil {
			continue
		}

		// 已退订的不再发
		unsubscribed, err := s.pushRepo.IsUnsubscribed(ctx, user.ID, models.UnsubscribeScopeNewContent)
		if err != nil {
			logx.Errorf("[push] 查退订状态失败（user_id=%s）: %v", user.ID, err)
			continue
		}
		if unsubscribed {
			continue
		}

		toDeliver = append(toDeliver, *user)
	}

	s.deliverUsers(ctx, toDeliver)
	return len(toDeliver), nil
}

// findSubscribers 找出开启了某个开关的用户（分页扫）
func (s *PushService) findSubscribers(ctx context.Context, channel string) ([]models.User, error) {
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

// maxArticlesPerEmail 单封邮件的文章数上限（兜底默认值）
func (s *PushService) maxArticlesPerEmail() int {
	if s.cfg != nil && s.cfg.MaxArticlesPerEmail > 0 {
		return s.cfg.MaxArticlesPerEmail
	}
	return 10
}

// ErrPushDisabled 推送功能开关关闭
var ErrPushDisabled = errors.New("push is disabled")

// stableRank 给待发条目算一个稳定的排序位次。
//
// 用 (article_id, user_id) 的哈希而不是递增序号 ——
// 这样无论入队顺序如何，同一篇文章在邮件里的相对位置是稳定的，
// 重复入队（去重命中）也不会打乱已有条目的位次。
func stableRank(articleID int64, userID string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strconv.FormatInt(articleID, 10) + ":" + userID))
	return int(h.Sum32() % 1000)
}
