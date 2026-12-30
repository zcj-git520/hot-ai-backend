package service

import (
	"context"
	"testing"

	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/utils/mailutil"
)

// 每日汇总邮件的退订链路：
//   1) 邮件里的链接带 scope=daily_digest
//   2) 点链接 → email_unsubscribes 落一行（合规事实）
//   3) 偏好里的 daily_digest 显式置 false（不能留 nil ——
//      nil 会回退到 weekly_digest 的值，用户明明点了退订却又被回退打开了）

func TestUnsubscribeDailyDigestDisablesPreferenceExplicitly(t *testing.T) {
	repo := &stubUserRepo{stored: &models.User{
		ID:    "u1",
		Email: "a@b.com",
		Preferences: models.UserPreferences{
			EmailNotifications: models.EmailNotificationSettings{
				SystemUpdate: true,
				NewContent:   true,
				WeeklyDigest: true,
			},
		},
	}}
	store := &stubUnsubscribeStore{}
	svc := NewUnsubscribeService(store, repo, "secret")

	token, err := mailutil.GenerateUnsubscribeToken("u1", "a@b.com", models.UnsubscribeScopeDailyDigest, "secret", 0)
	if err != nil {
		t.Fatalf("签发 token 失败: %v", err)
	}

	scope, err := svc.UnsubscribeByToken(context.Background(), token)
	if err != nil {
		t.Fatalf("退订失败: %v", err)
	}
	if scope != models.UnsubscribeScopeDailyDigest {
		t.Errorf("退订范围不对: %q", scope)
	}
	if !contains(store.added, models.UnsubscribeScopeDailyDigest) {
		t.Errorf("应当写 daily_digest 的退订记录: %v", store.added)
	}

	got := repo.stored.Preferences.EmailNotifications
	if got.DailyDigest == nil {
		t.Fatal("退订后 daily_digest 应当被显式置值（不能是 nil）")
	}
	if *got.DailyDigest {
		t.Error("退订后 daily_digest 应当是 false")
	}
	if got.DailyDigestEnabled() {
		t.Error("退订后每日汇总不应当再生效")
	}
	// 只影响对应范围的开关
	if !got.WeeklyDigest || !got.SystemUpdate || !got.NewContent {
		t.Error("退订 daily_digest 只应影响对应范围的开关")
	}
}

// scope=all 也要把 daily_digest 显式关掉。
func TestUnsubscribeAllAlsoDisablesDailyDigest(t *testing.T) {
	repo := &stubUserRepo{stored: &models.User{
		ID:    "u1",
		Email: "a@b.com",
		Preferences: models.UserPreferences{
			EmailNotifications: models.EmailNotificationSettings{
				SystemUpdate: true,
				NewContent:   true,
				WeeklyDigest: true,
			},
		},
	}}
	store := &stubUnsubscribeStore{}
	svc := NewUnsubscribeService(store, repo, "secret")

	token, err := mailutil.GenerateUnsubscribeToken("u1", "a@b.com", models.UnsubscribeScopeAll, "secret", 0)
	if err != nil {
		t.Fatalf("签发 token 失败: %v", err)
	}
	if _, err := svc.UnsubscribeByToken(context.Background(), token); err != nil {
		t.Fatalf("退订失败: %v", err)
	}

	got := repo.stored.Preferences.EmailNotifications
	if got.NewContent || got.WeeklyDigest || got.SystemUpdate {
		t.Errorf("退订全部后三个开关都应当关掉: %#v", got)
	}
	if got.DailyDigest == nil || *got.DailyDigest {
		t.Errorf("退订全部后 daily_digest 也应当被显式关掉: %#v", got)
	}
}
