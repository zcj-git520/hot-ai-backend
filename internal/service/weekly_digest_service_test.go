package service

import (
	"testing"
	"time"
)

// 周报选文窗口按 articles.created_at（入库时间）而不是 published_at（原文发布时间）。
// WeekWindow 算的就是这个窗口 —— 算错一天，周报就会漏掉/多带文章。

func TestWeekWindowIsMondayToMonday(t *testing.T) {
	start, end, err := WeekWindow("2026-W36")
	if err != nil {
		t.Fatalf("解析期号失败: %v", err)
	}
	if start.Weekday() != time.Monday {
		t.Errorf("窗口起点不是周一: %v", start.Weekday())
	}
	if end.Weekday() != time.Monday {
		t.Errorf("窗口终点不是周一: %v", end.Weekday())
	}
	if got := end.Sub(start); got != 7*24*time.Hour {
		t.Errorf("窗口长度不对: %v", got)
	}
	if start.Hour() != 0 || start.Minute() != 0 {
		t.Errorf("窗口起点应当是 00:00: %v", start)
	}
}

func TestWeekWindowStartMatchesISOMonday(t *testing.T) {
	start, _, err := WeekWindow("2026-W36")
	if err != nil {
		t.Fatalf("解析期号失败: %v", err)
	}
	year, week := start.ISOWeek()
	if year != 2026 || week != 36 {
		t.Errorf("窗口起点不在 2026-W36 内: %d-W%02d", year, week)
	}
}

// ISO 8601：包含 1 月 4 日的那一周是第 1 周。
// 2026-01-04 是周日 → 2026-W01 的周一是 2025-12-29。
func TestWeekWindowFirstWeekSpansYearEnd(t *testing.T) {
	start, end, err := WeekWindow("2026-W01")
	if err != nil {
		t.Fatalf("解析期号失败: %v", err)
	}
	if got := start.Format("2006-01-02"); got != "2025-12-29" {
		t.Errorf("2026-W01 的周一不对: %s", got)
	}
	if got := end.Format("2006-01-02"); got != "2026-01-05" {
		t.Errorf("2026-W01 的下周一不对: %s", got)
	}
}

func TestWeekWindowConsecutivePeriodsAreAdjacent(t *testing.T) {
	s1, e1, err := WeekWindow("2026-W36")
	if err != nil {
		t.Fatalf("解析期号失败: %v", err)
	}
	s2, e2, err := WeekWindow("2026-W37")
	if err != nil {
		t.Fatalf("解析期号失败: %v", err)
	}
	if !s2.Equal(e1) || !e2.Equal(s1.AddDate(0, 0, 14)) {
		t.Errorf("相邻两期窗口不连续: [%v,%v) vs [%v,%v)", s1, e1, s2, e2)
	}
}

func TestParseISOPeriodRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "2026", "2026-W", "2026-36", "26-W36", "2026-W00", "2026-W54", "1999-W01"} {
		if _, _, err := WeekWindow(bad); err == nil {
			t.Errorf("期号 %q 应当解析失败", bad)
		}
	}
}

// 时区：推送统一按东八区计算，服务器本地时区是 UTC 也不能把窗口整体挪 8 小时。
func TestPushLocationIsUTCPlus8(t *testing.T) {
	_, offset := time.Now().In(PushLocation()).Zone()
	if offset != 8*3600 {
		t.Errorf("推送时区应当是 UTC+8，实际偏移 %d 秒", offset)
	}
}
