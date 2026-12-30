package service

import (
	"context"
	"testing"

	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/utils/mailutil"
)

// 退订是合规硬要求：
//   1) 免登录 token 自证身份
//   2) 落 email_unsubscribes（含来源、可审计）
//   3) 重复退订幂等不报错
//   4) 退订后偏好开关同步关掉

func TestUnsubscribeByTokenWritesRecordAndDisablesPreference(t *testing.T) {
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

	token, err := mailutil.GenerateUnsubscribeToken("u1", "a@b.com", models.UnsubscribeScopeNewContent, "secret", 0)
	if err != nil {
		t.Fatalf("签发 token 失败: %v", err)
	}

	scope, err := svc.UnsubscribeByToken(context.Background(), token)
	if err != nil {
		t.Fatalf("退订失败: %v", err)
	}
	if scope != models.UnsubscribeScopeNewContent {
		t.Errorf("退订范围不对: %q", scope)
	}
	if !contains(store.added, models.UnsubscribeScopeNewContent) {
		t.Errorf("应当写退订记录: %v", store.added)
	}
	got := repo.stored.Preferences.EmailNotifications
	if got.NewContent {
		t.Error("退订后 new_content 应当被关掉")
	}
	if !got.WeeklyDigest || !got.SystemUpdate {
		t.Error("退订只应影响对应范围的开关")
	}
}

// 重复点同一条退订链接不能报错（幂等）。
func TestUnsubscribeIsIdempotent(t *testing.T) {
	repo := &stubUserRepo{stored: &models.User{ID: "u1", Email: "a@b.com"}}
	store := &stubUnsubscribeStore{}
	svc := NewUnsubscribeService(store, repo, "secret")

	token, err := mailutil.GenerateUnsubscribeToken("u1", "a@b.com", models.UnsubscribeScopeNewContent, "secret", 0)
	if err != nil {
		t.Fatalf("签发 token 失败: %v", err)
	}

	for i := 0; i < 3; i++ {
		if _, err := svc.UnsubscribeByToken(context.Background(), token); err != nil {
			t.Fatalf("第 %d 次退订应当成功（幂等）: %v", i+1, err)
		}
	}
}

// 无效 token 必须被拒绝（否则任何人都能退订别人的号）。
func TestUnsubscribeRejectsInvalidToken(t *testing.T) {
	repo := &stubUserRepo{stored: &models.User{ID: "u1"}}
	store := &stubUnsubscribeStore{}
	svc := NewUnsubscribeService(store, repo, "secret")

	if _, err := svc.UnsubscribeByToken(context.Background(), "garbage"); err != ErrInvalidUnsubscribeToken {
		t.Errorf("无效 token 应当返回 ErrInvalidUnsubscribeToken，实际: %v", err)
	}
	if len(store.added) != 0 {
		t.Errorf("无效 token 不该写退订记录: %v", store.added)
	}
}

// scope=all 应当把三个开关全关掉。
func TestUnsubscribeAllDisablesEverySwitch(t *testing.T) {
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
}
