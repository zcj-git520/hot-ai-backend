package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
)

// ────────────────────────────────────────────────────────────
// 每日汇总（daily_digest）的核心口径：
//   1) 选文窗口 = 昨天（Asia/Shanghai）
//   2) 同一用户同一内容日只发一封（幂等键 uk_delivery）
//   3) 超过单封上限时注明「另有 X 篇未列出」
//   4) 已退订（scope=daily_digest / all）的用户不发
// ────────────────────────────────────────────────────────────

// dailyStore 是「投递额度」仓储的假实现（替掉数据库）。
// 与 weekly_digest_dryrun_test.go 里的 fakeDigestStore 结构相同但独立一份，
// 免得两个用例互相干扰。
type dailyStore struct {
	unsubscribed map[string]bool
	delivered    map[string]bool

	deliveryRows int

	tryCreateCalls int
	markSentCalls  int
	markFailedCall int

	// 抢到的额度行（记录 channel/period，供断言用）
	channels []string
	periods  []string
}

func newDailyStore() *dailyStore {
	return &dailyStore{
		unsubscribed: map[string]bool{},
		delivered:    map[string]bool{},
	}
}

func (f *dailyStore) IsUnsubscribed(_ context.Context, userID, scope string) (bool, error) {
	// scope=all 视为退订全部
	if f.unsubscribed[userID] || f.unsubscribed[userID+"|"+scope] {
		return true, nil
	}
	// 退订 all → 所有 scope 都算退订
	if f.unsubscribed[userID+"|all"] {
		return true, nil
	}
	return false, nil
}

func (f *dailyStore) DeliveryExists(_ context.Context, userID, channel, period string) (bool, error) {
	return f.delivered[userID+"|"+channel+"|"+period], nil
}

func (f *dailyStore) TryCreateDelivery(_ context.Context, userID, channel, period string) (*models.EmailDelivery, bool, error) {
	f.tryCreateCalls++
	key := userID + "|" + channel + "|" + period
	if f.delivered[key] {
		return nil, false, nil
	}
	f.delivered[key] = true
	f.deliveryRows++
	f.channels = append(f.channels, channel)
	f.periods = append(f.periods, period)
	return &models.EmailDelivery{ID: uint(f.deliveryRows), UserID: userID, Channel: channel, Period: period}, true, nil
}

func (f *dailyStore) MarkDeliverySent(_ context.Context, _ uint, _ int) error {
	f.markSentCalls++
	return nil
}

func (f *dailyStore) MarkDeliveryFailed(_ context.Context, _ uint, _ int, _ string) error {
	f.markFailedCall++
	return nil
}

// dailyArticles 是选文来源的假实现。
type dailyArticles struct {
	articles []models.Article
	total    int64
	// 记录收到的窗口，供断言「窗口是昨天」
	gotStart time.Time
	gotEnd   time.Time
	gotLimit int
}

func (f *dailyArticles) GetCreatedBetween(_ context.Context, start, end time.Time, limit int) ([]models.Article, error) {
	f.gotStart = start
	f.gotEnd = end
	f.gotLimit = limit
	if limit > 0 && len(f.articles) > limit {
		return f.articles[:limit], nil
	}
	return f.articles, nil
}

func (f *dailyArticles) CountCreatedBetween(_ context.Context, _, _ time.Time) (int64, error) {
	return f.total, nil
}

// dailyUsers 是订阅用户仓储的假实现。
// 内嵌接口是为了不用把 UserRepository 的二十来个方法都实现一遍 ——
// 这里只会用到 FindSubscribers。
type dailyUsers struct {
	repository.UserRepository
	users []models.User
	// legacyUsers 宽口径（daily_digest_legacy）渠道返回的用户
	legacyUsers []models.User
	// lastChannel 记录上次查询用的渠道，供断言
	lastChannel string
}

func (f *dailyUsers) FindSubscribers(_ context.Context, channel string, _ string, _ int) ([]models.User, error) {
	f.lastChannel = channel
	if channel == "daily_digest_legacy" {
		return f.legacyUsers, nil
	}
	return f.users, nil
}

func newDailyTestService(store *dailyStore, arts *dailyArticles, users []models.User) *DailyDigestService {
	pushService := &PushService{cfg: &PushConfig{
		Enabled:           true,
		SiteName:          "Hot AI",
		BaseURL:           "http://1.15.230.107",
		SupportEmail:      "hot-ai@qq.com",
		UnsubscribeSecret: "test-secret",
	}}
	return &DailyDigestService{
		pushService: pushService,
		pushRepo:    store,
		userRepo:    &dailyUsers{users: users},
		articleRepo: arts,
		// 与 NewDailyDigestService 的默认值一致：只按 daily_digest / all 判定退订
		excludeLegacyUnsubscribes: false,
	}
}

var defaultDailyUsers = []models.User{
	{ID: "u1", Email: "u1@example.com"},
	{ID: "u2", Email: "u2@example.com"},
}

// ── 1) 选文窗口是「昨天」 ──

func TestDayWindowIsOneCalendarDay(t *testing.T) {
	start, end, err := DayWindow("2026-12-29")
	if err != nil {
		t.Fatalf("解析内容日失败: %v", err)
	}
	if got := start.Format("2006-01-02 15:04"); got != "2026-12-29 00:00" {
		t.Errorf("窗口起点应当是当天 00:00，实际 %s", got)
	}
	if got := end.Format("2006-01-02 15:04"); got != "2026-12-30 00:00" {
		t.Errorf("窗口终点应当是次日 00:00，实际 %s", got)
	}
	if got := end.Sub(start); got != 24*time.Hour {
		t.Errorf("窗口长度应当是一整天，实际 %v", got)
	}
}

// 时区固定东八区：服务器本地时区是 UTC 时，「昨天」不能整体错 8 小时。
func TestDayWindowUsesShanghaiTime(t *testing.T) {
	start, _, err := DayWindow("2026-12-29")
	if err != nil {
		t.Fatalf("解析内容日失败: %v", err)
	}
	if got := start.Location().String(); got != "CST" {
		t.Errorf("窗口应当按 Asia/Shanghai 算，实际时区 %s", got)
	}
	if start.Hour() != 0 || start.Minute() != 0 {
		t.Errorf("窗口起点应当是 00:00，实际 %v", start)
	}
}

func TestDayWindowRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "2026-12", "2026/12/29", "not-a-date", "2026-13-01"} {
		if _, _, err := DayWindow(bad); err == nil {
			t.Errorf("内容日 %q 应当解析失败", bad)
		}
	}
}

// 默认跑的是「昨天」的内容。
func TestPreviousDayPeriodIsYesterday(t *testing.T) {
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, PushLocation())
	if got := PreviousDayPeriod(now); got != "2026-12-29" {
		t.Errorf("上一内容日不对: %q", got)
	}
}

// 跨月/跨年边界。
func TestPreviousDayPeriodCrossesMonthBoundary(t *testing.T) {
	now := time.Date(2026, 3, 1, 9, 0, 0, 0, PushLocation())
	if got := PreviousDayPeriod(now); got != "2026-02-28" {
		t.Errorf("上一内容日不对: %q", got)
	}
	now = time.Date(2027, 1, 1, 9, 0, 0, 0, PushLocation())
	if got := PreviousDayPeriod(now); got != "2026-12-31" {
		t.Errorf("上一内容日不对: %q", got)
	}
}

// 选文用的窗口必须落在「昨天」这一天上。
func TestDailyDigestSelectsYesterdayWindow(t *testing.T) {
	store := newDailyStore()
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	if _, _, err := svc.SelectArticles(context.Background(), "2026-12-29", 50); err != nil {
		t.Fatalf("选文不应报错: %v", err)
	}
	if got := arts.gotStart.Format("2006-01-02 15:04"); got != "2026-12-29 00:00" {
		t.Errorf("选文窗口起点不对: %s", got)
	}
	if got := arts.gotEnd.Format("2006-01-02 15:04"); got != "2026-12-30 00:00" {
		t.Errorf("选文窗口终点不对: %s", got)
	}
}

// ── 2) 同一用户同一内容日只发一封 ──

func TestDailyDigestSameUserSameDayOnlyOnce(t *testing.T) {
	store := newDailyStore()
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	first, err := svc.Send(context.Background(), "2026-12-29", 50, false)
	if err != nil {
		t.Fatalf("第一次投递不应报错: %v", err)
	}
	if first.Sent != 2 {
		t.Errorf("第一次应当发出 2 封，实际 %d", first.Sent)
	}

	// 重跑同一内容日：幂等键命中，一个都不能再发。
	second, err := svc.Send(context.Background(), "2026-12-29", 50, false)
	if err != nil {
		t.Fatalf("重跑不应报错: %v", err)
	}
	if second.Sent != 0 {
		t.Errorf("重跑不该再发信，实际发出 %d 封", second.Sent)
	}
	if second.Skipped != 2 {
		t.Errorf("重跑应当两个用户都跳过，实际跳过 %d", second.Skipped)
	}
	if store.deliveryRows != 2 {
		t.Errorf("email_deliveries 行数应当还是 2，实际 %d", store.deliveryRows)
	}
}

// 幂等键的 channel 必须是 daily_digest，period 是内容日日期串。
func TestDailyDigestUsesDailyDigestChannelAndDatePeriod(t *testing.T) {
	store := newDailyStore()
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	if _, err := svc.Send(context.Background(), "2026-12-29", 50, false); err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	for _, ch := range store.channels {
		if ch != models.PushChannelDailyDigest {
			t.Errorf("渠道应当是 daily_digest，实际 %q", ch)
		}
	}
	for _, p := range store.periods {
		if p != "2026-12-29" {
			t.Errorf("period 应当是内容日日期串，实际 %q", p)
		}
	}
}

// 不同内容日是不同的一期 —— 每天一封，不是「一天只有一封就永远不发了」。
func TestDailyDigestDifferentDayIsNewPeriod(t *testing.T) {
	store := newDailyStore()
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	if _, err := svc.Send(context.Background(), "2026-12-29", 50, false); err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	res, err := svc.Send(context.Background(), "2026-12-30", 50, false)
	if err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	if res.Sent != 2 {
		t.Errorf("新的内容日应当照常发出 2 封，实际 %d", res.Sent)
	}
}

// ── 3) 超过上限时注明「另有 X 篇未列出」 ──

func TestDailyDigestNotesOmittedArticles(t *testing.T) {
	store := newDailyStore()
	// 窗口内共 12 篇，单封上限 3 篇
	arts := &dailyArticles{
		articles: []models.Article{
			{ID: 1, Title: "A"},
			{ID: 2, Title: "B"},
			{ID: 3, Title: "C"},
		},
		total: 12,
	}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	res, err := svc.Send(context.Background(), "2026-12-29", 3, false)
	if err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	if res.ArticleCount != 3 {
		t.Errorf("列出篇数应当是 3，实际 %d", res.ArticleCount)
	}
	if res.TotalArticleCount != 12 {
		t.Errorf("总篇数应当是 12，实际 %d", res.TotalArticleCount)
	}
	if res.OmittedCount != 9 {
		t.Errorf("未列出篇数应当是 9，实际 %d", res.OmittedCount)
	}

	// 邮件正文里必须注明「另有 9 篇未列出」
	msg, err := svc.buildDailyDigestMessage(defaultDailyUsers[0], arts.articles, res.OmittedCount)
	if err != nil {
		t.Fatalf("渲染邮件不应报错: %v", err)
	}
	if !strings.Contains(msg.TextBody, "另有 9 篇文章未列出") {
		t.Errorf("纯文本正文里应当注明「另有 9 篇未列出」，实际：\n%s", msg.TextBody)
	}
	if !strings.Contains(msg.HTMLBody, "另有 9 篇文章未列出") {
		t.Errorf("HTML 正文里应当注明「另有 9 篇未列出」，实际：\n%s", msg.HTMLBody)
	}
}

// 没超上限时不加这句提示。
func TestDailyDigestNoOmittedNoteWhenUnderLimit(t *testing.T) {
	store := newDailyStore()
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	msg, err := svc.buildDailyDigestMessage(defaultDailyUsers[0], arts.articles, 0)
	if err != nil {
		t.Fatalf("渲染邮件不应报错: %v", err)
	}
	if strings.Contains(msg.TextBody, "未列出") {
		t.Errorf("没超上限时不该出现「未列出」，实际：\n%s", msg.TextBody)
	}
}

// ── 4) 已退订的用户不发 ──

func TestDailyDigestSkipsUnsubscribedUser(t *testing.T) {
	store := newDailyStore()
	store.unsubscribed["u2|daily_digest"] = true
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	res, err := svc.Send(context.Background(), "2026-12-29", 50, false)
	if err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	if res.Sent != 1 {
		t.Errorf("应当只发出 1 封（u2 已退订），实际 %d", res.Sent)
	}
	if res.Skipped != 1 {
		t.Errorf("应当跳过 1 个用户，实际 %d", res.Skipped)
	}
	if store.delivered["u2|daily_digest|2026-12-29"] {
		t.Error("已退订的用户不该占额度行")
	}
	if !store.delivered["u1|daily_digest|2026-12-29"] {
		t.Error("没退订的用户应当占额度行")
	}
}

// scope=all 同样退订（IsUnsubscribed 本身就把 all 算进去）。
func TestDailyDigestSkipsUserUnsubscribedAll(t *testing.T) {
	store := newDailyStore()
	store.unsubscribed["u2|all"] = true
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	res, err := svc.Send(context.Background(), "2026-12-29", 50, false)
	if err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	if res.Sent != 1 {
		t.Errorf("应当只发出 1 封（u2 退订了全部），实际 %d", res.Sent)
	}
	if res.Skipped != 1 {
		t.Errorf("应当跳过 1 个用户，实际 %d", res.Skipped)
	}
}

// 老邮件渠道（new_content / weekly_digest）的退订记录默认**不**算退订 ——
// 与「daily_digest 缺失回退到 weekly_digest」的语义保持一致：
// 一个只退订过老渠道、但 daily_digest 偏好是开着的人，不该被静默挡在汇总之外。
func TestDailyDigestLegacyUnsubscribeDoesNotBlockByDefault(t *testing.T) {
	store := newDailyStore()
	store.unsubscribed["u2|new_content"] = true
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	res, err := svc.Send(context.Background(), "2026-12-29", 50, false)
	if err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	if res.Sent != 2 {
		t.Errorf("默认口径下应当发出 2 封，实际 %d", res.Sent)
	}
}

// 打开「老渠道退订也算」后，老记录就挡路了（合规上更保险的口径）。
func TestDailyDigestLegacyUnsubscribeCanBeEnabled(t *testing.T) {
	store := newDailyStore()
	store.unsubscribed["u2|new_content"] = true
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)
	svc.SetExcludeLegacyUnsubscribes(true)

	res, err := svc.Send(context.Background(), "2026-12-29", 50, false)
	if err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	if res.Sent != 1 {
		t.Errorf("应当只发出 1 封（u2 在老渠道退订过），实际 %d", res.Sent)
	}
	if res.Skipped != 1 {
		t.Errorf("应当跳过 1 个用户，实际 %d", res.Skipped)
	}
}

// dry-run：一个字节都不改库。
func TestDailyDigestDryRunDoesNotWriteAnything(t *testing.T) {
	store := newDailyStore()
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	res, err := svc.Send(context.Background(), "2026-12-29", 50, true)
	if err != nil {
		t.Fatalf("dry-run 不应报错: %v", err)
	}
	if store.tryCreateCalls != 0 {
		t.Errorf("dry-run 不该抢额度行（调用了 %d 次）", store.tryCreateCalls)
	}
	if store.markSentCalls != 0 || store.markFailedCall != 0 {
		t.Errorf("dry-run 不该标记投递结果（sent=%d failed=%d）", store.markSentCalls, store.markFailedCall)
	}
	if store.deliveryRows != 0 {
		t.Errorf("dry-run 不该写 email_deliveries，实际 %d 行", store.deliveryRows)
	}
	if res.Sent != 2 {
		t.Errorf("dry-run 的「本该发」封数不对: %d", res.Sent)
	}
}

// 窗口里没有文章就不发信。
func TestDailyDigestSkipsWhenNoArticles(t *testing.T) {
	store := newDailyStore()
	arts := &dailyArticles{articles: nil, total: 0}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	res, err := svc.Send(context.Background(), "2026-12-29", 50, false)
	if err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	if res.Sent != 0 {
		t.Errorf("没有文章时不该发信，实际发出 %d 封", res.Sent)
	}
	if store.deliveryRows != 0 {
		t.Errorf("没有文章时不该占额度行，实际 %d 行", store.deliveryRows)
	}
}

// ── 收件人筛选渠道 ──

// 默认走窄口径（daily_digest）：回退链只有 weekly_digest。
func TestDailyDigestUsesNarrowSubscriberChannelByDefault(t *testing.T) {
	store := newDailyStore()
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)

	if _, err := svc.Send(context.Background(), "2026-12-29", 50, false); err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	users := svc.userRepo.(*dailyUsers)
	if users.lastChannel != "daily_digest" {
		t.Errorf("默认应当走 daily_digest 渠道，实际 %q", users.lastChannel)
	}
}

// 打开 IncludeNewContentSubscribers 后走宽口径 ——
// 回退链多带上 new_content（「只勾过 new_content」的老用户不会彻底失联）。
func TestDailyDigestCanUseWideSubscriberChannel(t *testing.T) {
	store := newDailyStore()
	arts := &dailyArticles{articles: []models.Article{{ID: 1, Title: "A"}}, total: 1}
	svc := newDailyTestService(store, arts, defaultDailyUsers)
	svc.SetIncludeNewContentSubscribers(true)
	svc.userRepo.(*dailyUsers).legacyUsers = []models.User{
		{ID: "u3", Email: "u3@example.com"},
	}

	res, err := svc.Send(context.Background(), "2026-12-29", 50, false)
	if err != nil {
		t.Fatalf("投递不应报错: %v", err)
	}
	users := svc.userRepo.(*dailyUsers)
	if users.lastChannel != "daily_digest_legacy" {
		t.Errorf("应当走 daily_digest_legacy 渠道，实际 %q", users.lastChannel)
	}
	if res.Sent != 1 {
		t.Errorf("宽口径应当给 u3 发 1 封，实际 %d", res.Sent)
	}
}
