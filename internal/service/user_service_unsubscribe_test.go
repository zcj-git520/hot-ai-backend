package service

import (
	"context"
	"testing"

	"hot-ai-backend/internal/models"
)

// stubUnsubscribeStore 是退订名单的内存实现（替掉数据库）。
type stubUnsubscribeStore struct {
	added   []string // 记录写入过的 scope
	removed []string
}

func (s *stubUnsubscribeStore) AddUnsubscribe(ctx context.Context, userID, email, scope, tokenHash, source string) error {
	s.added = append(s.added, scope)
	return nil
}

func (s *stubUnsubscribeStore) RemoveUnsubscribe(ctx context.Context, userID, scope string) error {
	s.removed = append(s.removed, scope)
	return nil
}

func (s *stubUnsubscribeStore) IsUnsubscribed(ctx context.Context, userID, scope string) (bool, error) {
	return false, nil
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// 逐字段合并：只提交 new_content 时，另外两个开关不能被静默覆盖成 false。
func TestUpdateUserPreferencesMergesEmailNotifications(t *testing.T) {
	repo := &stubUserRepo{stored: &models.User{
		ID: "u1",
		Preferences: models.UserPreferences{
			EmailNotifications: models.EmailNotificationSettings{
				SystemUpdate: true,
				NewContent:   true,
				WeeklyDigest: true,
			},
		},
	}}
	svc := NewUserService(repo, nil)
	store := &stubUnsubscribeStore{}
	svc.SetPushRepository(store)

	off := false
	req := &UserPreferencesRequest{
		EmailNotifications: &EmailNotificationUpdate{NewContent: &off},
	}
	if err := svc.UpdateUserPreferences(context.Background(), "u1", req); err != nil {
		t.Fatalf("更新偏好失败: %v", err)
	}

	got := repo.stored.Preferences.EmailNotifications
	if got.NewContent {
		t.Error("new_content 应当被关掉")
	}
	if !got.SystemUpdate {
		t.Error("没提交 system_update，不该被改掉")
	}
	if !got.WeeklyDigest {
		t.Error("没提交 weekly_digest，不该被改掉")
	}

	// 关掉开关 → 联动写退订记录
	if !contains(store.added, models.UnsubscribeScopeNewContent) {
		t.Errorf("应当写 new_content 的退订记录，实际: %v", store.added)
	}
	if contains(store.added, models.UnsubscribeScopeWeeklyDigest) {
		t.Errorf("不该动 weekly_digest 的退订记录，实际: %v", store.added)
	}
}

// 打开开关 → 删掉对应的退订记录（重新订阅）。
func TestUpdateUserPreferencesResubscribeRemovesUnsubscribe(t *testing.T) {
	repo := &stubUserRepo{stored: &models.User{ID: "u1"}}
	svc := NewUserService(repo, nil)
	store := &stubUnsubscribeStore{}
	svc.SetPushRepository(store)

	on := true
	req := &UserPreferencesRequest{
		EmailNotifications: &EmailNotificationUpdate{NewContent: &on},
	}
	if err := svc.UpdateUserPreferences(context.Background(), "u1", req); err != nil {
		t.Fatalf("更新偏好失败: %v", err)
	}
	if !contains(store.removed, models.UnsubscribeScopeNewContent) {
		t.Errorf("应当删掉 new_content 的退订记录，实际: %v", store.removed)
	}
	if len(store.added) != 0 {
		t.Errorf("打开开关不该写退订记录，实际: %v", store.added)
	}
}

// 没注入退订仓储时，偏好本身照常保存（退订联动不能成为保存偏好的前置条件）。
func TestUpdateUserPreferencesWorksWithoutUnsubscribeStore(t *testing.T) {
	repo := &stubUserRepo{stored: &models.User{ID: "u1"}}
	svc := NewUserService(repo, nil)

	off := false
	req := &UserPreferencesRequest{
		EmailNotifications: &EmailNotificationUpdate{NewContent: &off},
	}
	if err := svc.UpdateUserPreferences(context.Background(), "u1", req); err != nil {
		t.Fatalf("更新偏好失败: %v", err)
	}
	if repo.stored.Preferences.EmailNotifications.NewContent {
		t.Error("new_content 应当被关掉")
	}
}

// ────────────────────────────────────────────────────────────
// daily_digest 的写入路径
//
// daily_digest 与 weekly_digest 各自独立：
//   - 显式提交 daily_digest → 只改 daily_digest，不动 weekly_digest
//   - 没提交 daily_digest → 不动它（保持「未设置」状态，继续享受回退）
// ────────────────────────────────────────────────────────────

func TestUpdateUserPreferencesWritesDailyDigestIndependently(t *testing.T) {
	repo := &stubUserRepo{stored: &models.User{
		ID: "u1",
		Preferences: models.UserPreferences{
			EmailNotifications: models.EmailNotificationSettings{
				SystemUpdate: true,
				NewContent:   true,
				WeeklyDigest: true,
			},
		},
	}}
	svc := NewUserService(repo, nil)
	store := &stubUnsubscribeStore{}
	svc.SetPushRepository(store)

	off := false
	req := &UserPreferencesRequest{
		EmailNotifications: &EmailNotificationUpdate{DailyDigest: &off},
	}
	if err := svc.UpdateUserPreferences(context.Background(), "u1", req); err != nil {
		t.Fatalf("更新偏好失败: %v", err)
	}

	got := repo.stored.Preferences.EmailNotifications
	if got.DailyDigest == nil {
		t.Fatal("提交了 daily_digest 就应当被写入")
	}
	if *got.DailyDigest {
		t.Error("daily_digest 应当被关掉")
	}
	// weekly_digest 不该被影响
	if !got.WeeklyDigest {
		t.Error("没提交 weekly_digest，不该被改掉")
	}
	if !got.SystemUpdate || !got.NewContent {
		t.Error("没提交其它开关，不该被改掉")
	}
	// 退订联动
	if !contains(store.added, models.UnsubscribeScopeDailyDigest) {
		t.Errorf("应当写 daily_digest 的退订记录，实际: %v", store.added)
	}
	if contains(store.added, models.UnsubscribeScopeWeeklyDigest) {
		t.Errorf("不该动 weekly_digest 的退订记录，实际: %v", store.added)
	}
}

// 没提交 daily_digest 时，它保持「未设置」——
// 这样「缺失回退到 weekly_digest」的语义才继续成立。
func TestUpdateUserPreferencesLeavesDailyDigestUnsetWhenNotSubmitted(t *testing.T) {
	repo := &stubUserRepo{stored: &models.User{
		ID: "u1",
		Preferences: models.UserPreferences{
			EmailNotifications: models.EmailNotificationSettings{
				SystemUpdate: true,
				NewContent:   true,
				WeeklyDigest: true,
			},
		},
	}}
	svc := NewUserService(repo, nil)
	store := &stubUnsubscribeStore{}
	svc.SetPushRepository(store)

	off := false
	req := &UserPreferencesRequest{
		EmailNotifications: &EmailNotificationUpdate{NewContent: &off},
	}
	if err := svc.UpdateUserPreferences(context.Background(), "u1", req); err != nil {
		t.Fatalf("更新偏好失败: %v", err)
	}

	got := repo.stored.Preferences.EmailNotifications
	if got.DailyDigest != nil {
		t.Error("没提交 daily_digest 时不该动它（应当保持 nil，继续享受回退）")
	}
	if !got.DailyDigestEnabled() {
		t.Error("回退后应当仍然生效（weekly_digest=true）")
	}
	if contains(store.added, models.UnsubscribeScopeDailyDigest) {
		t.Errorf("没提交 daily_digest 时不该写它的退订记录，实际: %v", store.added)
	}
}
