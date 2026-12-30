package service

import (
	"context"
	"testing"

	"hot-ai-backend/internal/models"
)

// ────────────────────────────────────────────────────────────
// 即时邮件通道（channel=new_content）已停用。
//
// owner 2026-12-30：「每天最多发一封邮件，前一天的即可，不能一直发」。
// 邮件改走每日汇总（cmd/daily-digest，channel=daily_digest）。
//
// 这里断言的是「开关关着时即时通道彻底不动」：
//   - 不抢 email_deliveries 额度行
//   - 不发信
//   - 不写 article_digest_items
//
// 站内通知不在这些路径里（fanOut 里单独写），行为未变 ——
// 见 fanOut 的注释。
// ────────────────────────────────────────────────────────────

// tryDeliverPending 在开关关着时必须直接返回，且不碰任何仓储。
// 用 nil 仓储构造是刻意的：一旦它去碰仓储就会 panic，测试立刻失败。
func TestTryDeliverPendingSkippedWhenNewContentEmailDisabled(t *testing.T) {
	svc := &PushService{cfg: &PushConfig{
		Enabled:                true,
		NewContentEmailEnabled: false,
	}}

	if err := svc.tryDeliverPending(context.Background(), models.User{ID: "u1", Email: "u1@example.com"}); err != nil {
		t.Fatalf("开关关着时不该报错: %v", err)
	}
}

// 开关打开时才走旧路径（这里只断言「会去碰仓储」——
// nil 仓储会 panic，正好证明它没有提前 return）。
func TestTryDeliverPendingProceedsWhenNewContentEmailEnabled(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("开关打开时应当继续走旧路径（这里预期 panic —— 说明它确实去碰了仓储）")
		}
	}()

	svc := &PushService{cfg: &PushConfig{
		Enabled:                true,
		NewContentEmailEnabled: true,
	}}
	// pushRepo 为 nil → 走到 CountFailedDeliveries 时 panic
	_ = svc.tryDeliverPending(context.Background(), models.User{ID: "u1", Email: "u1@example.com"})
}

// FlushOverflow 在开关关着时不发信。
func TestFlushOverflowSkippedWhenNewContentEmailDisabled(t *testing.T) {
	svc := &PushService{cfg: &PushConfig{
		Enabled:                true,
		NewContentEmailEnabled: false,
	}}

	// pushRepo 为 nil —— 开关关着时不该去查待发条目
	sent, err := svc.FlushOverflow(context.Background())
	if err != nil {
		t.Fatalf("开关关着时不该报错: %v", err)
	}
	if sent != 0 {
		t.Errorf("开关关着时不该发信，实际 %d", sent)
	}
}

// newContentEmailEnabled 的默认值语义：零值（未配置）= 关闭。
func TestNewContentEmailEnabledDefaultsToOff(t *testing.T) {
	svc := &PushService{cfg: &PushConfig{Enabled: true}}
	if svc.newContentEmailEnabled() {
		t.Error("未显式配置时（即时邮件通道）应当是关闭的")
	}
}
