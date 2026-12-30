package mailutil

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime/quotedprintable"
	"net/smtp"
	"strings"
)

// EmailMessage 一封待发送的邮件。
//
// 从原来只服务于「验证码」的 smtp.go 里抽出来的通用结构：
// 主题、正文（HTML + 纯文本）、以及可选的额外邮件头
// （推送邮件要用 List-Unsubscribe / List-Unsubscribe-Post 走 RFC 8058 一键退订）。
type EmailMessage struct {
	// To 收件人地址（单收件人；SMTP 的 RCPT TO 一次一个）
	To string
	// Subject 邮件主题
	Subject string
	// HTMLBody HTML 正文（与 TextBody 都给则走 multipart/alternative）
	HTMLBody string
	// TextBody 纯文本正文
	TextBody string
	// ExtraHeaders 额外邮件头，键为头名，值为头值。
	// 例：List-Unsubscribe: <https://.../api/user/unsubscribe?token=...>
	ExtraHeaders map[string]string
}

// SendEmail 发送一封邮件（通用入口）。
//
// 行为约定：
//   - config 为 nil 时走「日志模式」：只打印主题与收件人，不真正发信。
//     这样本地/测试环境没有 SMTP 也能跑通整条推送链路。
//   - config 非 nil 时走真实 SMTP（smtp.PlainAuth + STARTTLS 自动协商）。
//   - 单封邮件一次 TCP 连接，与原 SendVerificationEmail 的行为一致。
func SendEmail(config *SMTPConfig, msg *EmailMessage) error {
	if msg == nil {
		return fmt.Errorf("email message is nil")
	}
	if msg.To == "" {
		return fmt.Errorf("email recipient is empty")
	}

	if config == nil {
		// 开发模式：没有 SMTP 配置时只打印日志
		fmt.Printf("[邮件] 收件人：%s\n", msg.To)
		fmt.Printf("[邮件] 主题：%s\n", msg.Subject)
		for k, v := range msg.ExtraHeaders {
			fmt.Printf("[邮件] 头：%s: %s\n", k, v)
		}
		return nil
	}

	body := buildMIMEBody(config, msg)
	return sendRaw(config, msg.To, body)
}

// buildMIMEBody 组装完整邮件报文（multipart/alternative + quoted-printable）。
//
// 这段是从原 SendVerificationEmail 里 1:1 抽出来的 MIME 组装逻辑
// （smtp.go 的 MIME 组装段），行为不变，只是参数化。
func buildMIMEBody(config *SMTPConfig, msg *EmailMessage) []byte {
	var buf bytes.Buffer

	// 邮件头
	fmt.Fprintf(&buf, "From: \"%s\" <%s>\r\n", config.FromName, config.FromEmail)
	fmt.Fprintf(&buf, "To: %s\r\n", msg.To)
	fmt.Fprintf(&buf, "Subject: %s\r\n", encodeHeader(msg.Subject))
	fmt.Fprintf(&buf, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&buf, "Content-Type: multipart/alternative; boundary=\"BOUNDARY\"\r\n")

	// 额外邮件头（如 List-Unsubscribe）
	for k, v := range msg.ExtraHeaders {
		if k == "" || v == "" {
			continue
		}
		fmt.Fprintf(&buf, "%s: %s\r\n", k, v)
	}

	fmt.Fprintf(&buf, "\r\n--BOUNDARY\r\n")
	fmt.Fprintf(&buf, "Content-Type: text/plain; charset=UTF-8\r\n")
	fmt.Fprintf(&buf, "Content-Transfer-Encoding: quoted-printable\r\n")
	fmt.Fprintf(&buf, "\r\n")

	qp := quotedprintable.NewWriter(&buf)
	if msg.TextBody != "" {
		_, _ = qp.Write([]byte(msg.TextBody))
	}
	_ = qp.Close()

	fmt.Fprintf(&buf, "\r\n--BOUNDARY\r\n")
	fmt.Fprintf(&buf, "Content-Type: text/html; charset=UTF-8\r\n")
	fmt.Fprintf(&buf, "Content-Transfer-Encoding: quoted-printable\r\n")
	fmt.Fprintf(&buf, "\r\n")

	qp = quotedprintable.NewWriter(&buf)
	if msg.HTMLBody != "" {
		_, _ = qp.Write([]byte(msg.HTMLBody))
	}
	_ = qp.Close()

	fmt.Fprintf(&buf, "\r\n--BOUNDARY--\r\n")

	return buf.Bytes()
}

// sendRaw 把组装好的报文交给 SMTP 服务器。
func sendRaw(config *SMTPConfig, to string, body []byte) error {
	addr := fmt.Sprintf("%s:%d", config.Server, config.Port)
	auth := smtp.PlainAuth("", config.Username, config.Password, config.Server)

	if err := smtp.SendMail(addr, auth, config.FromEmail, []string{to}, body); err != nil {
		return fmt.Errorf("failed to send email: %w", err)
	}
	return nil
}

// encodeHeader 编码邮件头里的非 ASCII 字符（主题里的中文）。
//
// RFC 822 的邮件头只能是 ASCII，主题里的中文必须用
// `=?UTF-8?B?<base64>?=` 形式，否则部分邮件客户端会显示乱码。
// ASCII 主题原样输出，不做无谓的改写。
func encodeHeader(s string) string {
	if isASCII(s) {
		return s
	}
	return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
}

// isASCII 判断字符串是否全是可打印 ASCII。
func isASCII(s string) bool {
	for _, r := range s {
		if r < 32 || r > 126 {
			return false
		}
	}
	return true
}

// TrimSubject 去掉主题首尾空白（渲染模板时用）。
func TrimSubject(s string) string { return strings.TrimSpace(s) }
