package models

import (
	"encoding/json"
	"testing"
)

// daily_digest 是后加的开关，存量用户的 preferences 里根本没有这个键。
// 「缺失」与「显式 false」必须分得开，否则存量用户会被静默关掉。
//
// 相关口径：
//   - 读：daily_digest 缺失 → 回退到 weekly_digest 的值
//   - 写：daily_digest 与 weekly_digest 各自独立（显式写 daily_digest 不动 weekly_digest）

func TestDailyDigestFallsBackToWeeklyDigestWhenMissing(t *testing.T) {
	var p UserPreferences
	raw := `{"email_notifications":{"system_update":false,"new_content":true,"weekly_digest":true}}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if !p.EmailNotifications.DailyDigestEnabled() {
		t.Error("daily_digest 缺失时应当回退到 weekly_digest=true")
	}
	if p.EmailNotifications.DailyDigest != nil {
		t.Error("缺失时不应把 daily_digest 写成显式值（否则就丢了「未设置」这个状态）")
	}
}

func TestDailyDigestFallsBackToWeeklyDigestFalse(t *testing.T) {
	var p UserPreferences
	raw := `{"email_notifications":{"system_update":false,"new_content":false,"weekly_digest":false}}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if p.EmailNotifications.DailyDigestEnabled() {
		t.Error("daily_digest 缺失且 weekly_digest=false 时应当是关闭")
	}
}

// 显式 false 不回退 —— 用户明确关掉了，不能因为 weekly_digest=true 又打开。
func TestDailyDigestExplicitFalseDoesNotFallBack(t *testing.T) {
	var p UserPreferences
	raw := `{"email_notifications":{"system_update":false,"new_content":true,"weekly_digest":true,"daily_digest":false}}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if p.EmailNotifications.DailyDigestEnabled() {
		t.Error("显式设了 daily_digest=false 就不该回退")
	}
	if p.EmailNotifications.DailyDigest == nil {
		t.Error("显式值应当被解析出来")
	}
}

// 显式 true 与 weekly_digest 无关。
func TestDailyDigestExplicitTrueIsIndependent(t *testing.T) {
	var p UserPreferences
	raw := `{"email_notifications":{"system_update":false,"new_content":false,"weekly_digest":false,"daily_digest":true}}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if !p.EmailNotifications.DailyDigestEnabled() {
		t.Error("显式设了 daily_digest=true 应当是开启")
	}
	if p.EmailNotifications.WeeklyDigest {
		t.Error("weekly_digest 不该被 daily_digest 影响（输入是 false，输出也该是 false）")
	}
}

// 写回时「未设置」不该落成 JSON null ——
// JSON null 会被 JSON_EXTRACT 取成字符串 'null'，破坏 SQL 侧的缺失判定。
func TestDailyDigestUnsetIsOmittedOnWrite(t *testing.T) {
	p := UserPreferences{
		EmailNotifications: EmailNotificationSettings{
			SystemUpdate: false,
			NewContent:   true,
			WeeklyDigest: true,
		},
	}
	data, err := p.Value()
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if got, _ := data.(string); contains(got, "daily_digest") {
		t.Errorf("未设置时不该写出 daily_digest 键，实际: %s", got)
	}
}

// 显式 false 必须写出去（否则「用户关了」这个状态会丢）。
func TestDailyDigestExplicitFalseIsWritten(t *testing.T) {
	p := UserPreferences{
		EmailNotifications: EmailNotificationSettings{
			SystemUpdate: false,
			NewContent:   true,
			WeeklyDigest: true,
		},
	}
	p.EmailNotifications.SetDailyDigest(false)

	data, err := p.Value()
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if got, _ := data.(string); !contains(got, `"daily_digest":false`) {
		t.Errorf("显式 false 应当写出去，实际: %s", got)
	}
}

// SetDailyDigest 不该动 weekly_digest。
func TestSetDailyDigestDoesNotTouchWeeklyDigest(t *testing.T) {
	s := EmailNotificationSettings{SystemUpdate: true, NewContent: true, WeeklyDigest: true}
	s.SetDailyDigest(false)
	if !s.WeeklyDigest {
		t.Error("SetDailyDigest 不该改 weekly_digest")
	}
	if s.DailyDigestEnabled() {
		t.Error("SetDailyDigest(false) 之后应当是关闭")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
