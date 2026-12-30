package service

import (
	"testing"
	"time"
)

// 「同一用户每小时最多 1 封」的时间窗锚点是 HourPeriod ——
// email_deliveries 的唯一键 uk_delivery(user_id, channel, period) 里存的就是它。
// 所以这个函数的正确性直接决定「每小时最多一封」这条口径能不能成立。

func TestHourPeriodUsesShanghaiTime(t *testing.T) {
	// 2026-12-29 15:00 +08:00
	tm := time.Date(2026, 12, 29, 15, 0, 0, 0, PushLocation())
	if got := HourPeriod(tm); got != "2026-12-29T15" {
		t.Errorf("小时桶不对: %q", got)
	}
}

func TestHourPeriodIsIndependentOfServerTimezone(t *testing.T) {
	// 同一个绝对时刻，用 UTC 表示和用东八区表示，必须落到同一个小时桶。
	utc := time.Date(2026, 12, 29, 7, 30, 0, 0, time.UTC)
	local := utc.In(PushLocation())
	if HourPeriod(utc) != HourPeriod(local) {
		t.Errorf("同一时刻的小时桶不一致: %q vs %q", HourPeriod(utc), HourPeriod(local))
	}
	// 07:30 UTC == 15:30 +08:00 → 15 点桶
	if got := HourPeriod(utc); got != "2026-12-29T15" {
		t.Errorf("小时桶不对: %q", got)
	}
}

func TestHourPeriodChangesEveryHour(t *testing.T) {
	base := time.Date(2026, 12, 29, 15, 0, 0, 0, PushLocation())
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		seen[HourPeriod(base.Add(time.Duration(i)*time.Hour))] = true
	}
	if len(seen) != 3 {
		t.Errorf("相邻三小时应产生三个不同的时间窗，实际: %v", seen)
	}
}

// 周报的期号用 ISO 周编号。注意 ISO 周年与日历年在年末可能不一致
// （2025-12-29 已经属于 2026-W01），所以不能自己算 % 52。

func TestISOWeekPeriod(t *testing.T) {
	// 2026 年第 1 周的周一其实是 2025-12-29（ISO：包含 1 月 4 日的那一周是第 1 周）
	if got := ISOWeekPeriod(time.Date(2025, 12, 29, 9, 0, 0, 0, PushLocation())); got != "2026-W01" {
		t.Errorf("期号不对: %q", got)
	}
	// 下一个周一就进入第 2 周
	if got := ISOWeekPeriod(time.Date(2026, 1, 5, 9, 0, 0, 0, PushLocation())); got != "2026-W02" {
		t.Errorf("期号不对: %q", got)
	}
}

func TestPreviousPeriodCrossesYearBoundary(t *testing.T) {
	// 2026-01-05（2026-W01 的周一）跑任务时，要发的是上一期 = 2025-12-29 那一周，
	// 而那一周在 ISO 口径里属于 2026-W01（不是 2025-W53）。
	now := time.Date(2026, 1, 5, 9, 0, 0, 0, PushLocation())
	got := PreviousPeriod(now)
	if got != "2026-W01" {
		t.Errorf("上一期期号不对: %q", got)
	}

	// 再往前一周就落到 2025 年的最后一周
	prev := PreviousPeriod(now.AddDate(0, 0, -7))
	if prev != "2025-W52" {
		t.Errorf("再上一期的期号不对: %q", prev)
	}
}

// stableRank 决定同一篇文章在邮件里的排序位次。
// 它必须是稳定的（同样的入参永远给同样的结果），
// 否则重复入队（去重命中）会打乱已有条目的位次。

func TestStableRankIsDeterministic(t *testing.T) {
	a := stableRank(42, "user-1")
	b := stableRank(42, "user-1")
	if a != b {
		t.Errorf("stableRank 不稳定: %d vs %d", a, b)
	}
	if a < 0 || a > 999 {
		t.Errorf("stableRank 越界: %d", a)
	}
}

func TestStableRankDiffersPerUserAndArticle(t *testing.T) {
	if stableRank(42, "user-1") == stableRank(42, "user-2") &&
		stableRank(42, "user-1") == stableRank(43, "user-1") {
		t.Error("不同用户/文章的位次不应完全相同")
	}
}
