package service

import (
	"context"
	"errors"
	"fmt"

	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/utils/mailutil"
)

// ErrInvalidUnsubscribeToken token 无效或已过期
var ErrInvalidUnsubscribeToken = errors.New("invalid unsubscribe token")

// ErrUnsubscribeUserNotFound token 指向的用户不存在（用户被删了）
var ErrUnsubscribeUserNotFound = errors.New("user not found")

// UnsubscribeService 退订服务。
//
// 两种退订入口：
//   - 邮件里的退订链接（免登录 token 自证身份）→ UnsubscribeByToken
//   - 用户在偏好设置里关掉开关 → 在 UpdateUserPreferences 里联动写退订记录
//
// 两条路最终都落到 email_unsubscribes 表 ——
// 那是「已经退订」这个事实的单一事实源（带时间戳与来源，可审计）。
type UnsubscribeService struct {
	pushRepo UnsubscribeStore
	userRepo repository.UserRepository
	secret   string
}

// NewUnsubscribeService 创建退订服务实例
func NewUnsubscribeService(pushRepo UnsubscribeStore, userRepo repository.UserRepository, secret string) *UnsubscribeService {
	return &UnsubscribeService{pushRepo: pushRepo, userRepo: userRepo, secret: secret}
}

// UnsubscribeByToken 处理邮件退订链接。
//
// 幂等：重复点同一条链接不报错（email_unsubscribes 的 uk_user_scope
// 保证一个用户一个 scope 只有一行；已退订过再点，直接返回成功）。
func (s *UnsubscribeService) UnsubscribeByToken(ctx context.Context, token string) (string, error) {
	parsed, err := mailutil.ParseUnsubscribeToken(token, s.unsubscribeSecret())
	if err != nil {
		return "", ErrInvalidUnsubscribeToken
	}

	scope := parsed.Scope
	if scope == "" {
		scope = models.UnsubscribeScopeAll
	}

	// 幂等写入：重复退订不报错
	if err := s.pushRepo.AddUnsubscribe(ctx, parsed.UserID, parsed.Email, scope,
		mailutil.HashUnsubscribeToken(token), "link"); err != nil {
		return "", fmt.Errorf("record unsubscribe: %w", err)
	}

	// 同步关掉偏好里的对应开关 —— 否则 UI 上还显示「已订阅」，
	// 用户会以为没退成功，又点一次。
	if err := s.disablePreference(ctx, parsed.UserID, scope); err != nil {
		return "", err
	}

	return scope, nil
}

// disablePreference 把某个 scope 对应的偏好开关置为 false
func (s *UnsubscribeService) disablePreference(ctx context.Context, userID, scope string) error {
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("load user: %w", err)
	}
	if user == nil {
		// 用户不存在 —— token 里的 userID 无效
		return ErrUnsubscribeUserNotFound
	}

	switch scope {
	case models.UnsubscribeScopeNewContent:
		user.Preferences.EmailNotifications.NewContent = false
	case models.UnsubscribeScopeWeeklyDigest:
		user.Preferences.EmailNotifications.WeeklyDigest = false
	case models.UnsubscribeScopeDailyDigest:
		// 每日汇总邮件（当前唯一的邮件通道）的退订。
		// 显式写成 false —— 不能留 nil（nil 会回退到 weekly_digest 的值，
		// 用户明明点了退订却又被回退打开了）。
		user.Preferences.EmailNotifications.SetDailyDigest(false)
	case models.UnsubscribeScopeSystemUpdate:
		user.Preferences.EmailNotifications.SystemUpdate = false
	case models.UnsubscribeScopeAll:
		user.Preferences.EmailNotifications.NewContent = false
		user.Preferences.EmailNotifications.WeeklyDigest = false
		user.Preferences.EmailNotifications.SystemUpdate = false
		user.Preferences.EmailNotifications.SetDailyDigest(false)
	default:
		return fmt.Errorf("unknown unsubscribe scope: %q", scope)
	}

	return s.userRepo.Update(ctx, user)
}

// unsubscribeSecret 退订 token 的签名密钥
func (s *UnsubscribeService) unsubscribeSecret() string {
	return s.secret
}
