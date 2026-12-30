package service

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
)

// ────────────────────────────────────────────────────────────
// 周报的 --dry-run 必须是纯只读：一个字节都不改库。
//
// 之前的实现是「先 TryCreateDelivery 抢一行额度 → 打印 → 再 Delete 掉」，
// 严格说不是纯只读（库里留有短暂写痕迹）。现在 dry-run 分支前置，
// 根本不碰 email_deliveries 的额度行。
// ────────────────────────────────────────────────────────────

// fakeDigestStore 假实现「投递额度」仓储：
// 记录每一次会写库的调用，并维护 email_deliveries / article_digest_items 的行数。
type fakeDigestStore struct {
	unsubscribed map[string]bool
	delivered    map[string]bool

	// email_deliveries 行数（抢一行 +1）
	deliveryRows int
	// article_digest_items 行数（本服务不写明细，恒为 0；留着是为了断言它没被动过）
	digestItemRows int

	tryCreateCalls int
	markSentCalls  int
	markFailedCall int
}

func newFakeDigestStore() *fakeDigestStore {
	return &fakeDigestStore{
		unsubscribed: map[string]bool{},
		delivered:    map[string]bool{},
	}
}

func (f *fakeDigestStore) IsUnsubscribed(_ context.Context, userID, _ string) (bool, error) {
	return f.unsubscribed[userID], nil
}

func (f *fakeDigestStore) DeliveryExists(_ context.Context, userID, channel, period string) (bool, error) {
	return f.delivered[userID+"|"+channel+"|"+period], nil
}

func (f *fakeDigestStore) TryCreateDelivery(_ context.Context, userID, channel, period string) (*models.EmailDelivery, bool, error) {
	f.tryCreateCalls++
	key := userID + "|" + channel + "|" + period
	if f.delivered[key] {
		return nil, false, nil
	}
	f.delivered[key] = true
	f.deliveryRows++
	return &models.EmailDelivery{ID: uint(f.deliveryRows), UserID: userID, Channel: channel, Period: period}, true, nil
}

func (f *fakeDigestStore) MarkDeliverySent(_ context.Context, _ uint, _ int) error {
	f.markSentCalls++
	return nil
}

func (f *fakeDigestStore) MarkDeliveryFailed(_ context.Context, _ uint, _ int, _ string) error {
	f.markFailedCall++
	return nil
}

// fakeArticleSource 假选文来源（固定返回两篇）
type fakeArticleSource struct {
	articles []models.Article
}

func (f *fakeArticleSource) GetCreatedBetween(_ context.Context, _, _ time.Time, _ int) ([]models.Article, error) {
	return f.articles, nil
}

// fakeUserRepo 假订阅用户仓储。
// 内嵌接口是为了不用把 UserRepository 的二十来个方法都实现一遍 ——
// 这里只会用到 FindSubscribers。
type fakeUserRepo struct {
	repository.UserRepository
	users []models.User
}

func (f *fakeUserRepo) FindSubscribers(_ context.Context, _ string, _ string, _ int) ([]models.User, error) {
	return f.users, nil
}

func newDigestTestService(store *fakeDigestStore, testRecipient string) (*WeeklyDigestService, *fakeUserRepo) {
	users := &fakeUserRepo{users: []models.User{
		{ID: "u1", Email: "qa-designer@hotai.test"},
		{ID: "u2", Email: "qa-user-b@hotai.test"},
	}}
	articles := &fakeArticleSource{articles: []models.Article{
		{ID: 1, Title: "文章一"},
		{ID: 2, Title: "文章二"},
	}}
	pushService := &PushService{cfg: &PushConfig{
		Enabled:           true,
		SiteName:          "Hot AI",
		BaseURL:           "http://1.15.230.107",
		SupportEmail:      "hot-ai@qq.com",
		UnsubscribeSecret: "test-secret",
		TestRecipient:     testRecipient,
	}}
	svc := &WeeklyDigestService{
		pushService: pushService,
		pushRepo:    store,
		userRepo:    users,
		articleRepo: articles,
	}
	return svc, users
}

// dry-run：零写入。
// 断言 email_deliveries 与 article_digest_items 的行数都不变，
// 且一次都没调用过会写库的额度操作（TryCreateDelivery / MarkDelivery*）。
func TestWeeklyDigestDryRunDoesNotWriteAnything(t *testing.T) {
	store := newFakeDigestStore()
	svc, _ := newDigestTestService(store, "")

	beforeDeliveries := store.deliveryRows
	beforeDigestItems := store.digestItemRows

	result, err := svc.Send(context.Background(), "2026-W36", 10, true)
	if err != nil {
		t.Fatalf("dry-run 不应报错: %v", err)
	}

	if store.tryCreateCalls != 0 {
		t.Errorf("dry-run 不该抢额度行（TryCreateDelivery 调用了 %d 次）", store.tryCreateCalls)
	}
	if store.markSentCalls != 0 || store.markFailedCall != 0 {
		t.Errorf("dry-run 不该标记投递结果（sent=%d failed=%d）", store.markSentCalls, store.markFailedCall)
	}
	if store.deliveryRows != beforeDeliveries {
		t.Errorf("email_deliveries 行数变了: %d → %d", beforeDeliveries, store.deliveryRows)
	}
	if store.digestItemRows != beforeDigestItems {
		t.Errorf("article_digest_items 行数变了: %d → %d", beforeDigestItems, store.digestItemRows)
	}

	// 输出信息不能少：期号 / 篇数 / 订阅用户数 / 本该发几封
	if result.Period != "2026-W36" {
		t.Errorf("期号不对: %s", result.Period)
	}
	if result.ArticleCount != 2 {
		t.Errorf("选中篇数不对: %d", result.ArticleCount)
	}
	if result.Subscribers != 2 {
		t.Errorf("订阅用户数不对: %d", result.Subscribers)
	}
	if result.Sent != 2 {
		t.Errorf("dry-run 的「本该发」封数不对: %d", result.Sent)
	}
	if result.Failed != 0 {
		t.Errorf("dry-run 不该有失败: %d", result.Failed)
	}
}

// 对照组：正式路径就是要抢额度行。
// 这条断言的作用是证明上面的 dry-run 断言真的能抓到写库
// （否则「没写库」可能只是因为根本没走到那一步）。
func TestWeeklyDigestRealRunCreatesDeliveryRow(t *testing.T) {
	store := newFakeDigestStore()
	svc, _ := newDigestTestService(store, "")

	beforeDeliveries := store.deliveryRows

	result, err := svc.Send(context.Background(), "2026-W36", 10, false)
	if err != nil {
		t.Fatalf("正式投递不应报错: %v", err)
	}

	if store.tryCreateCalls == 0 {
		t.Errorf("正式路径应当抢额度行（TryCreateDelivery 一次都没调用）")
	}
	if store.deliveryRows != beforeDeliveries+2 {
		t.Errorf("email_deliveries 行数应当 +2: %d → %d", beforeDeliveries, store.deliveryRows)
	}
	if result.Sent != 2 {
		t.Errorf("发出数不对: %d", result.Sent)
	}
}

// ────────────────────────────────────────────────────────────
// Push.TestRecipient：测试收件人重定向。
//
// 空 = 不重定向（行为与之前完全一致）；
// 非空 = 所有推送邮件的 To: 都用它，但投递记录仍按 user_id 归属。
// ────────────────────────────────────────────────────────────

func TestRecipientAddressEmptyKeepsUserEmail(t *testing.T) {
	svc := &PushService{cfg: &PushConfig{}}
	if got := svc.RecipientAddress("qa-designer@hotai.test"); got != "qa-designer@hotai.test" {
		t.Errorf("TestRecipient 为空时应当用用户自己的邮箱，实际 %s", got)
	}
}

func TestRecipientAddressRedirectsWhenConfigured(t *testing.T) {
	svc := &PushService{cfg: &PushConfig{TestRecipient: "real-owner@example.com"}}
	if got := svc.RecipientAddress("qa-designer@hotai.test"); got != "real-owner@example.com" {
		t.Errorf("应当重定向到测试收件箱，实际 %s", got)
	}
}

// 抓 mailutil.SendEmail 在开发模式（无 SMTP）下打到 stdout 的
// 「[邮件] 收件人：xxx」，用来断言真正发出去的信寄给了谁。
func captureMailOutput(t *testing.T, fn func()) string {
	t.Helper()

	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("创建管道失败: %v", err)
	}
	os.Stdout = w

	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()

	fn()

	w.Close()
	os.Stdout = old
	return <-done
}

// TestRecipient 非空时：收件地址被重定向，但投递记录仍属于原用户。
func TestWeeklyDigestRedirectsRecipientButKeepsDeliveryOwner(t *testing.T) {
	store := newFakeDigestStore()
	svc, _ := newDigestTestService(store, "real-owner@example.com")

	out := captureMailOutput(t, func() {
		if _, err := svc.Send(context.Background(), "2026-W36", 10, false); err != nil {
			t.Fatalf("正式投递不应报错: %v", err)
		}
	})

	if !strings.Contains(out, "real-owner@example.com") {
		t.Errorf("邮件应当寄到测试收件箱，输出里没有：\n%s", out)
	}
	if strings.Contains(out, "收件人：qa-designer@hotai.test") {
		t.Errorf("邮件不该寄到 qa 的 .test 邮箱，输出里却有：\n%s", out)
	}
	// 投递记录仍然按 user_id 归属（qa 用户自己的行，状态照常）
	if !store.delivered["u1|weekly_digest|2026-W36"] || !store.delivered["u2|weekly_digest|2026-W36"] {
		t.Errorf("投递记录应当仍归属原用户，实际: %v", store.delivered)
	}
	if store.deliveryRows != 2 {
		t.Errorf("email_deliveries 行数不对: %d", store.deliveryRows)
	}
}

// TestRecipient 为空时：收件地址就是用户自己的邮箱（行为不变）。
func TestWeeklyDigestWithoutRedirectUsesUserEmail(t *testing.T) {
	store := newFakeDigestStore()
	svc, _ := newDigestTestService(store, "")

	out := captureMailOutput(t, func() {
		if _, err := svc.Send(context.Background(), "2026-W36", 10, false); err != nil {
			t.Fatalf("正式投递不应报错: %v", err)
		}
	})

	if !strings.Contains(out, "收件人：qa-designer@hotai.test") {
		t.Errorf("TestRecipient 为空时应当寄给用户自己的邮箱，输出里没有：\n%s", out)
	}
}
