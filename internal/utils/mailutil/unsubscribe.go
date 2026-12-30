package mailutil

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// UnsubscribeToken 免登录退订 token 携带的信息。
//
// 退订链接是邮件里的一个 URL，用户点它时没有登录态 ——
// 身份只能靠 token 自证，所以 token 必须签名（HMAC-SHA256），
// 且要带过期时间与作用范围（scope）。
type UnsubscribeToken struct {
	// UserID 用户 ID
	UserID string
	// Email 收件人邮箱（退订落库时一并记录，便于审计）
	Email string
	// Scope 退订范围：all / new_content / weekly_digest / system_update
	Scope string
	// ExpiresAt 过期时间
	ExpiresAt time.Time
}

// ErrInvalidUnsubscribeToken token 缺失或格式不对
var ErrInvalidUnsubscribeToken = errors.New("invalid unsubscribe token")

// ErrUnsubscribeTokenExpired token 已过期
var ErrUnsubscribeTokenExpired = errors.New("unsubscribe token has expired")

// ErrUnsubscribeTokenSignature token 签名不匹配（被篡改或 secret 不一致）
var ErrUnsubscribeTokenSignature = errors.New("unsubscribe token signature mismatch")

// UnsubscribeTokenTTL 退订 token 的有效期。
//
// 法规只要求「拒绝继续接收的联系方式 30 日内有效」，
// 但退订链接是邮件里的长期入口 —— 用户可能几个月后才点它。
// 所以给 1 年，比法规要求宽松，避免用户点旧邮件里的链接点不动。
const UnsubscribeTokenTTL = 365 * 24 * time.Hour

// GenerateUnsubscribeToken 签发免登录退订 token。
//
// 复用 mail.go 里已有的 HMAC-SHA256 + base64url 模式（payload.signature）：
//
//	payload = userID|email|scope|expiredAtUnix
//	signature = HMAC-SHA256(payload, secret)
//	token = base64url(payload + "." + signature)
//
// secret 用的是服务的签名密钥（与 JWT secret 分开配置更好，
// 但实现上复用同一个 secret 也能工作 —— 退订 token 与 JWT 的攻击面不同）。
func GenerateUnsubscribeToken(userID, email, scope, secret string, ttl time.Duration) (string, error) {
	if userID == "" || email == "" || scope == "" || secret == "" {
		return "", errors.New("invalid parameters")
	}
	if ttl <= 0 {
		ttl = UnsubscribeTokenTTL
	}

	expiresAt := time.Now().Add(ttl)
	payload := fmt.Sprintf("%s|%s|%s|%d", userID, email, scope, expiresAt.Unix())
	signature := generateHMAC(payload, secret)

	token := fmt.Sprintf("%s.%s", payload, signature)
	return base64.URLEncoding.EncodeToString([]byte(token)), nil
}

// ParseUnsubscribeToken 校验并解析退订 token。
//
// 校验三件事：签名是否匹配（防篡改）、是否过期、payload 字段是否齐全。
// 任何一项不过都返回错误 —— 退订端点据此拒绝。
func ParseUnsubscribeToken(tokenString, secret string) (*UnsubscribeToken, error) {
	if tokenString == "" || secret == "" {
		return nil, ErrInvalidUnsubscribeToken
	}

	decoded, err := base64.URLEncoding.DecodeString(tokenString)
	if err != nil {
		return nil, ErrInvalidUnsubscribeToken
	}

	parts := splitToken(string(decoded))
	if len(parts) != 2 {
		return nil, ErrInvalidUnsubscribeToken
	}

	payload, signature := parts[0], parts[1]

	// 签名校验：常量时间比较，避免时序侧信道
	expected := generateHMAC(payload, secret)
	if !hmacEqual(signature, expected) {
		return nil, ErrUnsubscribeTokenSignature
	}

	payloadParts := splitStringByDelimiter(payload, '|')
	if len(payloadParts) != 4 {
		return nil, ErrInvalidUnsubscribeToken
	}

	var expiresAtUnix int64
	if _, err := fmt.Sscanf(payloadParts[3], "%d", &expiresAtUnix); err != nil {
		return nil, ErrInvalidUnsubscribeToken
	}
	if time.Now().Unix() > expiresAtUnix {
		return nil, ErrUnsubscribeTokenExpired
	}

	return &UnsubscribeToken{
		UserID:    payloadParts[0],
		Email:     payloadParts[1],
		Scope:     payloadParts[2],
		ExpiresAt: time.Unix(expiresAtUnix, 0),
	}, nil
}

// HashUnsubscribeToken 计算 token 的 SHA-256 十六进制摘要。
//
// 落库到 email_unsubscribes.token_hash 用的是摘要而不是明文 token：
// 审计时能证明「用的是哪一次点击的链接」，但泄露库里也拿不到可直接用的退订链接。
func HashUnsubscribeToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// hmacEqual 常量时间字符串比较。
func hmacEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}
