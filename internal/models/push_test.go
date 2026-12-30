package models

import "testing"

// 站内通知的去重键：同一篇文章对同一用户只写一行。
// 唯一索引 uk_dedupe 建在 notifications.dedupe_key 上（迁移 035）。

func TestNotificationDedupeKey(t *testing.T) {
	got := NotificationDedupeKey(123, "user-abc")
	want := "article:123:user-abc"
	if got != want {
		t.Errorf("去重键不对: %q", got)
	}
}

func TestNotificationDedupeKeyDiffersPerUserAndArticle(t *testing.T) {
	if NotificationDedupeKey(1, "u1") == NotificationDedupeKey(1, "u2") {
		t.Error("不同用户的去重键不应相同")
	}
	if NotificationDedupeKey(1, "u1") == NotificationDedupeKey(2, "u1") {
		t.Error("不同文章的去重键不应相同")
	}
}
