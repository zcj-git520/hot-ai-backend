package mailutil

import (
	"strings"
	"testing"
)

// 邮件模板的硬要求：
//   1) 必须带真实可用的退订链接（正文里出现，不能只在注释里）
//   2) 必须带联系邮箱（法规第十四条：提供拒绝继续接收的联系方式）
//   3) 文章标题/摘要要转义，不能把外部内容原样塞进 HTML

func TestArticleDigestTemplateContainsUnsubscribeLink(t *testing.T) {
	unsub := "http://1.15.230.107/api/user/unsubscribe?token=abc"
	subject, htmlBody, textBody := ArticleDigestTemplate([]DigestArticle{
		{Title: "AI 大模型新进展", Summary: "摘要内容", URL: "http://1.15.230.107/articles/1"},
	}, DigestOptions{
		SiteName:       "Hot AI",
		UnsubscribeURL: unsub,
		SupportEmail:   "hot-ai@qq.com",
	})

	if !strings.Contains(htmlBody, unsub) {
		t.Error("HTML 正文里必须有退订链接")
	}
	if !strings.Contains(textBody, unsub) {
		t.Error("纯文本正文里必须有退订链接")
	}
	if !strings.Contains(htmlBody, "hot-ai@qq.com") {
		t.Error("页脚必须有联系邮箱")
	}
	if subject == "" {
		t.Error("主题不能为空")
	}
}

func TestArticleDigestTemplateSingleArticleSubject(t *testing.T) {
	subject, _, _ := ArticleDigestTemplate([]DigestArticle{
		{Title: "AI 大模型新进展", URL: "http://x/articles/1"},
	}, DigestOptions{SiteName: "Hot AI", IsSummary: false})

	if !strings.Contains(subject, "AI 大模型新进展") {
		t.Errorf("单篇推送的主题应当带上文章标题: %q", subject)
	}
}

func TestArticleDigestTemplateSummarySubject(t *testing.T) {
	subject, htmlBody, _ := ArticleDigestTemplate([]DigestArticle{
		{Title: "A", URL: "http://x/articles/1"},
		{Title: "B", URL: "http://x/articles/2"},
	}, DigestOptions{SiteName: "Hot AI", IsSummary: true})

	if !strings.Contains(subject, "2") {
		t.Errorf("汇总邮件的主题应当带上篇数: %q", subject)
	}
	if !strings.Contains(htmlBody, "2") {
		t.Error("汇总邮件正文应当体现篇数")
	}
}

// 外部内容（标题/摘要）必须转义，否则采集到的标题里带 <script> 就能在邮件里执行。
func TestArticleDigestTemplateEscapesUntrustedContent(t *testing.T) {
	_, htmlBody, _ := ArticleDigestTemplate([]DigestArticle{
		{Title: `<script>alert("x")</script>`, Summary: `<img src=x onerror=1>`},
	}, DigestOptions{SiteName: "Hot AI"})

	if strings.Contains(htmlBody, "<script>alert") {
		t.Error("标题里的 script 标签没有被转义")
	}
	if strings.Contains(htmlBody, "<img src=x onerror") {
		t.Error("摘要里的 img 标签没有被转义")
	}
	if !strings.Contains(htmlBody, "&lt;script&gt;") {
		t.Error("转义后的标题应当以实体形式出现")
	}
}

// 会员文章要在邮件里标出来（用户点了才发现要会员就晚了）。
func TestArticleDigestTemplateMarksMemberOnlyArticles(t *testing.T) {
	_, htmlBody, textBody := ArticleDigestTemplate([]DigestArticle{
		{Title: "会员文章", AccessLevel: 2},
	}, DigestOptions{SiteName: "Hot AI"})

	if !strings.Contains(htmlBody, "会员") {
		t.Error("HTML 里应当标出仅会员可读")
	}
	if !strings.Contains(textBody, "会员") {
		t.Error("纯文本里应当标出仅会员可读")
	}
}

// 中文主题必须编码成 RFC 2047 形式，否则部分客户端显示乱码。
func TestEncodeHeaderEncodesNonASCII(t *testing.T) {
	got := encodeHeader("Hot AI：新文章")
	if !strings.HasPrefix(got, "=?UTF-8?B?") {
		t.Errorf("中文主题应当被 base64 编码: %q", got)
	}
	if encodeHeader("plain ascii") != "plain ascii" {
		t.Error("纯 ASCII 主题不该被改写")
	}
}

// 没有 SMTP 配置时（开发/预演模式），发送函数只打日志不报错 ——
// 这样本地也能把整条推送链路跑通。
func TestSendEmailWithoutSMTPConfigDoesNotFail(t *testing.T) {
	err := SendEmail(nil, &EmailMessage{
		To:       "a@b.com",
		Subject:  "标题",
		TextBody: "正文",
	})
	if err != nil {
		t.Errorf("无 SMTP 配置时不应报错: %v", err)
	}
}

func TestSendEmailRejectsEmptyRecipient(t *testing.T) {
	if err := SendEmail(nil, &EmailMessage{Subject: "x"}); err == nil {
		t.Error("空收件人应当报错")
	}
	if err := SendEmail(nil, nil); err == nil {
		t.Error("空邮件应当报错")
	}
}
