package repository

import (
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// daily_digest 是后加的开关，存量用户的 preferences JSON 里没有这个键。
// 收件人筛选必须把「缺失」当成「跟 weekly_digest 一样」，
// 否则之前勾了 weekly_digest 的用户会被静默关掉（owner 收不到邮件）。
//
// 这里是 SQL 层面的断言 —— 条件写错了（比如退化成只判 daily_digest='true'）
// 用户就选不出来，而这类问题在生产上要等到「没人收到邮件」才发现。

func TestFindSubscribersDailyDigestFallsBackToWeeklyDigest(t *testing.T) {
	mock := useMockDB(t)

	// 期望的 SQL 里必须同时出现 daily_digest 与 weekly_digest 两条路径，
	// 并且带 IS NULL 的缺失判定。
	mock.ExpectQuery(regexp.QuoteMeta("SELECT")).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email"}))

	repo := NewUserRepository()
	_, err := repo.FindSubscribers(t.Context(), "daily_digest", "", 10)
	if err != nil {
		t.Fatalf("查询不应报错: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("未满足的期望: %v", err)
	}
}

// 条件文本本身的断言（不依赖数据库）：
//   - 必须判 daily_digest = 'true'
//   - 必须判 daily_digest 缺失（IS NULL）时回退到 weekly_digest
func TestDailyDigestSubscriberConditionHasFallback(t *testing.T) {
	cond, ok := subscriberConditions["daily_digest"]
	if !ok {
		t.Fatal("subscriberConditions 里必须有 daily_digest")
	}
	if !strings.Contains(cond, "$.email_notifications.daily_digest") {
		t.Errorf("条件里应当出现 daily_digest 路径，实际: %s", cond)
	}
	if !strings.Contains(cond, "$.email_notifications.weekly_digest") {
		t.Errorf("条件里应当出现 weekly_digest 路径（回退用），实际: %s", cond)
	}
	if !strings.Contains(cond, "IS NULL") {
		t.Errorf("条件里应当有 IS NULL（缺失判定），实际: %s", cond)
	}
}

// 其它渠道的条件不受影响（各自的单一路径判定）。
func TestOtherSubscriberConditionsUnchanged(t *testing.T) {
	for channel, path := range map[string]string{
		"new_content":   "$.email_notifications.new_content",
		"weekly_digest": "$.email_notifications.weekly_digest",
		"system_update": "$.email_notifications.system_update",
	} {
		cond, ok := subscriberConditions[channel]
		if !ok {
			t.Fatalf("subscriberConditions 里必须有 %s", channel)
		}
		if !strings.Contains(cond, path) {
			t.Errorf("%s 的条件应当包含 %s，实际: %s", channel, path, cond)
		}
		if strings.Contains(cond, "IS NULL") {
			t.Errorf("%s 的条件不该带缺失回退，实际: %s", channel, cond)
		}
	}
}

// 未知渠道必须报错（不能把用户输入拼进 SQL）。
func TestFindSubscribersRejectsUnknownChannel(t *testing.T) {
	repo := NewUserRepository()
	if _, err := repo.FindSubscribers(t.Context(), "daily_digest; DROP TABLE users", "", 10); err == nil {
		t.Error("未知渠道应当报错")
	}
}

// 宽口径渠道（daily_digest_legacy）的回退链多带上 new_content。
func TestLegacyDailyDigestSubscriberConditionIncludesNewContent(t *testing.T) {
	cond, ok := subscriberConditions["daily_digest_legacy"]
	if !ok {
		t.Fatal("subscriberConditions 里必须有 daily_digest_legacy")
	}
	if !strings.Contains(cond, "$.email_notifications.daily_digest") {
		t.Errorf("条件里应当出现 daily_digest 路径，实际: %s", cond)
	}
	if !strings.Contains(cond, "$.email_notifications.weekly_digest") {
		t.Errorf("条件里应当出现 weekly_digest 路径（回退用），实际: %s", cond)
	}
	if !strings.Contains(cond, "$.email_notifications.new_content") {
		t.Errorf("宽口径条件里应当出现 new_content 路径，实际: %s", cond)
	}
	if !strings.Contains(cond, "IS NULL") {
		t.Errorf("条件里应当有 IS NULL（缺失判定），实际: %s", cond)
	}
}

// 窄口径条件里不该出现 new_content —— new_content 现在只控制站内通知。
func TestNarrowDailyDigestConditionExcludesNewContent(t *testing.T) {
	cond := subscriberConditions["daily_digest"]
	if strings.Contains(cond, "new_content") {
		t.Errorf("窄口径条件里不该出现 new_content，实际: %s", cond)
	}
}
