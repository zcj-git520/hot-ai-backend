package mailutil

import (
	"fmt"
)

// SMTPConfig SMTP 服务器配置
type SMTPConfig struct {
	Server   string // SMTP 服务器地址，如 smtp.gmail.com
	Port     int    // 端口，如 587
	Username string // 用户名
	Password string // 密码或应用专用密码
	FromName string // 发件人名称
	FromEmail string // 发件人邮箱
}

// SendVerificationEmail 发送验证码邮件
//
// 对外行为与重构前完全一致（同样的 MIME 结构、同样的主题、同样的正文、
// config 为 nil 时只打日志不发信）—— 区别只是实现改为调用通用发送函数
// SendEmail，模板正文抽到了 verificationTemplate 里。
func SendVerificationEmail(config *SMTPConfig, to, code string) error {
	if config == nil {
		// 如果没有配置，只打印日志（开发模式）
		fmt.Printf("[验证码邮件] 收件人：%s\n", to)
		fmt.Printf("[验证码邮件] 主题：Hot AI 注册验证码\n")
		fmt.Printf("[验证码邮件] 验证码：%s\n", code)
		fmt.Printf("[验证码邮件] 有效期：5 分钟\n")
		return nil
	}

	subject, htmlBody, textBody := verificationTemplate(code)

	return SendEmail(config, &EmailMessage{
		To:       to,
		Subject:  subject,
		HTMLBody: htmlBody,
		TextBody: textBody,
	})
}
