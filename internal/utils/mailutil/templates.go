package mailutil

import (
	"fmt"
	"html"
	"strings"
)

// verificationTemplate 验证码邮件模板（HTML + 纯文本）。
//
// 从原 smtp.go 里原样搬出来的：视觉风格（紫色渐变头 + 卡片正文 + 页脚）
// 与文案都不动，避免改动已经发出去过的邮件样式。
func verificationTemplate(code string) (subject, htmlBody, textBody string) {
	subject = "Hot AI 注册验证码"

	htmlBody = fmt.Sprintf(`
<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <style>
        body {
            font-family: Arial, sans-serif;
            line-height: 1.6;
            color: #333;
        }
        .container {
            max-width: 600px;
            margin: 0 auto;
            padding: 20px;
        }
        .header {
            background: linear-gradient(135deg, #667eea 0%%, #764ba2 100%%);
            color: white;
            padding: 30px;
            text-align: center;
            border-radius: 8px 8px 0 0;
        }
        .content {
            background: #f9f9f9;
            padding: 30px;
            border: 1px solid #e0e0e0;
        }
        .code-box {
            background: white;
            border-left: 4px solid #4CAF50;
            padding: 20px;
            margin: 20px 0;
            text-align: center;
        }
        .code {
            font-size: 32px;
            font-weight: bold;
            color: #4CAF50;
            letter-spacing: 5px;
            margin: 10px 0;
        }
        .footer {
            background: #f1f1f1;
            padding: 20px;
            text-align: center;
            font-size: 12px;
            color: #666;
            border-radius: 0 0 8px 8px;
        }
        .warning {
            background: #fff3cd;
            border-left: 4px solid #ffc107;
            padding: 15px;
            margin: 20px 0;
            font-size: 14px;
        }
    </style>
</head>
<body>
    <div class="container">
        <div class="header">
            <h1>🔐 Hot AI</h1>
            <p>AI 热点追踪平台</p>
        </div>

        <div class="content">
            <h2>欢迎加入 Hot AI！</h2>
            <p>您正在注册 Hot AI 账号，请使用以下验证码完成注册：</p>

            <div class="code-box">
                <p style="margin: 0; color: #666;">验证码</p>
                <div class="code">%s</div>
                <p style="margin: 0; color: #999; font-size: 14px;">有效期 5 分钟</p>
            </div>

            <div class="warning">
                <strong>⚠️ 重要提示：</strong>
                <ul style="margin: 10px 0;">
                    <li>此验证码仅用于本次注册使用</li>
                    <li>请勿将验证码告知他人</li>
                    <li>如果您未请求注册，请忽略此邮件</li>
                </ul>
            </div>

            <p>祝您使用愉快！</p>
            <p>Hot AI 团队</p>
        </div>

        <div class="footer">
            <p>此邮件由系统自动发送，请勿回复</p>
            <p>&copy; 2026 Hot AI. All rights reserved.</p>
        </div>
    </div>
</body>
</html>
`, code)

	textBody = fmt.Sprintf(`欢迎加入 Hot AI！

您的注册验证码是：%s

有效期：5 分钟

重要提示：
- 此验证码仅用于本次注册使用
- 请勿将验证码告知他人
- 如果您未请求注册，请忽略此邮件

祝使用愉快！
Hot AI 团队
`, code)

	return subject, htmlBody, textBody
}

// DigestArticle 汇总邮件里的一篇文章。
type DigestArticle struct {
	// Title 文章标题
	Title string
	// Summary 文章摘要
	Summary string
	// URL 文章链接（站内绝对 URL）
	URL string
	// AccessLevel 访问等级（1=普通用户可读，2=会员）
	AccessLevel int
}

// DigestOptions 汇总邮件的渲染参数。
type DigestOptions struct {
	// SiteName 站点名（邮件抬头）
	SiteName string
	// ArticleURL 文章详情页的基地址（拼 article.ID 得到完整链接）
	ArticleURL string
	// UnsubscribeURL 退订链接（必须真实可用，落地后端端点）
	UnsubscribeURL string
	// SupportEmail 发件人/联系邮箱（法规第十四条要求提供拒绝继续接收的联系方式）
	SupportEmail string
	// IsSummary true=汇总邮件（多篇），false=单篇推送
	IsSummary bool
	// SubjectPrefix 主题前缀（可选）。
	// 非空时主题渲染成「<前缀>：N 篇新文章」，
	// 用来区分不同渠道（每日汇总 vs 周报 vs 即时推送），
	// 空时行为与之前完全一致。
	SubjectPrefix string
	// ExtraNote 正文末尾的补充说明（可选）。
	// 每日汇总用它标注「另有 X 篇未列出」（超出单封上限的部分）。
	// 空时行为与之前完全一致。
	ExtraNote string
}

// ArticleDigestTemplate 渲染「文章推送 / 文章汇总」邮件模板。
//
// 同一封邮件同时给出版式（HTML）与纯文本版本：
//   - HTML：沿用验证码邮件的视觉风格（紫色渐变头 + 卡片正文 + 页脚）
//   - 纯文本：给只看纯文本的客户端兜底
//
// 合规要点：
//   - 退订链接放在正文顶部附近（不只是页脚小字）
//   - 页脚带发件人邮箱（拒绝继续接收的联系方式）
func ArticleDigestTemplate(articles []DigestArticle, opts DigestOptions) (subject, htmlBody, textBody string) {
	siteName := opts.SiteName
	if siteName == "" {
		siteName = "Hot AI"
	}

	if opts.IsSummary {
		if opts.SubjectPrefix != "" {
			subject = fmt.Sprintf("%s：%d 篇新文章", opts.SubjectPrefix, len(articles))
		} else {
			subject = fmt.Sprintf("%s：%d 篇新文章", siteName, len(articles))
		}
	} else {
		title := ""
		if len(articles) > 0 {
			title = articles[0].Title
		}
		subject = fmt.Sprintf("%s：新文章《%s》", siteName, title)
	}

	// ── HTML ──
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <style>
        body { font-family: Arial, sans-serif; line-height: 1.6; color: #333; }
        .container { max-width: 600px; margin: 0 auto; padding: 20px; }
        .header {
            background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
            color: white; padding: 30px; text-align: center;
            border-radius: 8px 8px 0 0;
        }
        .content { background: #f9f9f9; padding: 30px; border: 1px solid #e0e0e0; }
        .article { background: white; padding: 18px; margin: 16px 0; border-left: 4px solid #667eea; }
        .article-title { font-size: 17px; font-weight: bold; margin: 0 0 8px 0; }
        .article-summary { margin: 0 0 10px 0; color: #555; }
        .article-link { color: #667eea; font-size: 14px; text-decoration: none; }
        .member-tag {
            display: inline-block; background: #fff3cd; color: #856404;
            font-size: 12px; padding: 2px 8px; border-radius: 3px; margin-left: 6px;
        }
        .unsubscribe-box {
            background: #fff8e1; border: 1px solid #ffe082;
            padding: 14px; margin: 20px 0; font-size: 13px;
        }
        .footer {
            background: #f1f1f1; padding: 20px; text-align: center;
            font-size: 12px; color: #666; border-radius: 0 0 8px 8px;
        }
        .footer a { color: #667eea; }
    </style>
</head>
<body>
    <div class="container">
        <div class="header">
            <h1>📰 `)
	b.WriteString(html.EscapeString(siteName))
	b.WriteString(`</h1>
            <p>AI 热点追踪平台</p>
        </div>

        <div class="content">
`)
	if opts.IsSummary {
		b.WriteString(fmt.Sprintf("            <p>你有 <strong>%d</strong> 篇新文章值得关注：</p>\n", len(articles)))
	} else {
		b.WriteString("            <p>有一篇新文章发布：</p>\n")
	}

	for _, a := range articles {
		b.WriteString(`            <div class="article">
`)
		b.WriteString(fmt.Sprintf("                <p class=\"article-title\">%s", html.EscapeString(a.Title)))
		if a.AccessLevel >= 2 {
			b.WriteString(`<span class="member-tag">仅会员可读全文</span>`)
		}
		b.WriteString("</p>\n")
		if a.Summary != "" {
			b.WriteString(fmt.Sprintf("                <p class=\"article-summary\">%s</p>\n", html.EscapeString(a.Summary)))
		}
		if a.URL != "" {
			b.WriteString(fmt.Sprintf("                <a class=\"article-link\" href=\"%s\">阅读全文 →</a>\n", html.EscapeString(a.URL)))
		}
		b.WriteString("            </div>\n")
	}

	if opts.ExtraNote != "" {
		b.WriteString(`            <p class="article-summary" style="margin-top: 16px;">`)
		b.WriteString(html.EscapeString(opts.ExtraNote))
		b.WriteString("</p>\n")
	}

	if opts.UnsubscribeURL != "" {
		b.WriteString(`            <div class="unsubscribe-box">
                不再想收到这类邮件？<a href="`)
		b.WriteString(html.EscapeString(opts.UnsubscribeURL))
		b.WriteString(`">点击这里退订</a>（立即生效，无需登录）
            </div>
`)
	}

	b.WriteString(`        </div>

        <div class="footer">
`)
	if opts.SupportEmail != "" {
		b.WriteString(fmt.Sprintf("            <p>如需停止接收此类邮件，请回复本邮件或联系 %s</p>\n", html.EscapeString(opts.SupportEmail)))
	}
	if opts.UnsubscribeURL != "" {
		b.WriteString(fmt.Sprintf("            <p><a href=\"%s\">退订此类邮件</a></p>\n", html.EscapeString(opts.UnsubscribeURL)))
	}
	b.WriteString(`            <p>此邮件由系统自动发送，请勿回复</p>
            <p>&copy; 2026 Hot AI. All rights reserved.</p>
        </div>
    </div>
</body>
</html>
`)

	// ── 纯文本 ──
	var t strings.Builder
	if opts.IsSummary {
		t.WriteString(fmt.Sprintf("%s：%d 篇新文章\n\n", siteName, len(articles)))
	} else {
		t.WriteString(fmt.Sprintf("%s：新文章\n\n", siteName))
	}
	for _, a := range articles {
		t.WriteString(fmt.Sprintf("* %s\n", a.Title))
		if a.AccessLevel >= 2 {
			t.WriteString("  （仅会员可读全文）\n")
		}
		if a.Summary != "" {
			t.WriteString(fmt.Sprintf("  %s\n", a.Summary))
		}
		if a.URL != "" {
			t.WriteString(fmt.Sprintf("  链接：%s\n", a.URL))
		}
		t.WriteString("\n")
	}
	if opts.ExtraNote != "" {
		t.WriteString(opts.ExtraNote + "\n\n")
	}
	if opts.UnsubscribeURL != "" {
		t.WriteString(fmt.Sprintf("不再想收到这类邮件？点击退订（立即生效）：%s\n", opts.UnsubscribeURL))
	}
	if opts.SupportEmail != "" {
		t.WriteString(fmt.Sprintf("如需停止接收此类邮件，请联系 %s\n", opts.SupportEmail))
	}
	t.WriteString("\n此邮件由系统自动发送，请勿回复\n")
	t.WriteString("© 2026 Hot AI. All rights reserved.\n")

	return subject, b.String(), t.String()
}
