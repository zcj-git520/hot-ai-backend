package mailutil

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"
)

const testSecret = "unit-test-secret"

// 退订链接是免登录的 —— token 自证身份，所以必须：
//   1) 能原样解析回来
//   2) 被篡改后签名校验必须失败
//   3) 过期后必须拒绝
//   4) 用别的 secret 签发的 token 必须拒绝

func TestUnsubscribeTokenRoundTrip(t *testing.T) {
	token, err := GenerateUnsubscribeToken("user-1", "a@b.com", "new_content", testSecret, time.Hour)
	if err != nil {
		t.Fatalf("签发 token 失败: %v", err)
	}

	parsed, err := ParseUnsubscribeToken(token, testSecret)
	if err != nil {
		t.Fatalf("解析 token 失败: %v", err)
	}
	if parsed.UserID != "user-1" || parsed.Email != "a@b.com" || parsed.Scope != "new_content" {
		t.Errorf("token 内容不对: %#v", parsed)
	}
}

func TestUnsubscribeTokenRejectsTamperedPayload(t *testing.T) {
	token, err := GenerateUnsubscribeToken("user-1", "a@b.com", "new_content", testSecret, time.Hour)
	if err != nil {
		t.Fatalf("签发 token 失败: %v", err)
	}

	decoded, err := base64.URLEncoding.DecodeString(token)
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}

	// 把 userID 换成别人的
	tampered := strings.Replace(string(decoded), "user-1", "user-2", 1)
	if tampered == string(decoded) {
		t.Fatal("测试数据没改到，token 里应当含 user-1")
	}
	tamperedToken := base64.URLEncoding.EncodeToString([]byte(tampered))

	if _, err := ParseUnsubscribeToken(tamperedToken, testSecret); err == nil {
		t.Error("被篡改的 token 应当解析失败")
	}
}

func TestUnsubscribeTokenRejectsWrongSecret(t *testing.T) {
	token, err := GenerateUnsubscribeToken("user-1", "a@b.com", "new_content", testSecret, time.Hour)
	if err != nil {
		t.Fatalf("签发 token 失败: %v", err)
	}
	if _, err := ParseUnsubscribeToken(token, "another-secret"); err == nil {
		t.Error("用别的 secret 签发的 token 应当解析失败")
	}
}

func TestUnsubscribeTokenRejectsExpired(t *testing.T) {
	// 手工造一个「已经过期」的 token：payload 的过期时间取一小时前，签名照算。
	payload := fmt.Sprintf("%s|%s|%s|%d", "user-1", "a@b.com", "new_content",
		time.Now().Add(-time.Hour).Unix())
	signature := generateHMAC(payload, testSecret)
	token := base64.URLEncoding.EncodeToString([]byte(payload + "." + signature))

	if _, err := ParseUnsubscribeToken(token, testSecret); err == nil {
		t.Error("过期的 token 应当解析失败")
	}
}

// TTL 传 0（或负数）时用默认有效期（1 年）—— 不能因为传了 0 就签出一个立刻过期的 token。
func TestUnsubscribeTokenDefaultTTL(t *testing.T) {
	token, err := GenerateUnsubscribeToken("user-1", "a@b.com", "new_content", testSecret, 0)
	if err != nil {
		t.Fatalf("签发 token 失败: %v", err)
	}
	parsed, err := ParseUnsubscribeToken(token, testSecret)
	if err != nil {
		t.Fatalf("默认 TTL 的 token 应当有效: %v", err)
	}
	if parsed.ExpiresAt.Before(time.Now()) {
		t.Error("默认 TTL 应当落在未来")
	}
}

func TestUnsubscribeTokenRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "not-base64!!", base64.URLEncoding.EncodeToString([]byte("no-dot"))} {
		if _, err := ParseUnsubscribeToken(bad, testSecret); err == nil {
			t.Errorf("垃圾 token %q 应当解析失败", bad)
		}
	}
}

func TestUnsubscribeTokenRequiresParameters(t *testing.T) {
	if _, err := GenerateUnsubscribeToken("", "a@b.com", "new_content", testSecret, time.Hour); err == nil {
		t.Error("缺 userID 应当报错")
	}
	if _, err := GenerateUnsubscribeToken("u1", "", "new_content", testSecret, time.Hour); err == nil {
		t.Error("缺 email 应当报错")
	}
	if _, err := GenerateUnsubscribeToken("u1", "a@b.com", "", testSecret, time.Hour); err == nil {
		t.Error("缺 scope 应当报错")
	}
	if _, err := GenerateUnsubscribeToken("u1", "a@b.com", "new_content", "", time.Hour); err == nil {
		t.Error("缺 secret 应当报错")
	}
}

// 落库用的是 token 的 SHA-256 摘要，不是明文 —— 泄露库也拿不到可直接用的退订链接。
func TestHashUnsubscribeTokenIsStable(t *testing.T) {
	token := "some-token"
	h1 := HashUnsubscribeToken(token)
	h2 := HashUnsubscribeToken(token)
	if h1 != h2 {
		t.Errorf("摘要不稳定: %s vs %s", h1, h2)
	}
	if len(h1) != 64 {
		t.Errorf("摘要长度不对（应为 SHA-256 十六进制）: %s", h1)
	}
	if h1 == token {
		t.Error("落库的应当是摘要而不是明文")
	}
}
