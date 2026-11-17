package crawler

import "testing"

func TestContentFingerprintIgnoresWhitespaceAndTags(t *testing.T) {
	a := contentFingerprint("<p>你好   世界</p>\n<div>再见</div>")
	b := contentFingerprint("你好世界再见")
	if a == "" {
		t.Fatal("指纹不应为空")
	}
	if a != b {
		t.Fatalf("去空白/标签后指纹应相同: %q vs %q", a, b)
	}
}

func TestContentFingerprintDiffersForDifferentContent(t *testing.T) {
	if contentFingerprint("文章甲") == contentFingerprint("文章乙") {
		t.Fatal("不同内容指纹不应相同")
	}
}

func TestContainsChinese(t *testing.T) {
	if !containsChinese("这是一段中文内容") {
		t.Error("中文应被识别")
	}
	if containsChinese("this is entirely english text") {
		t.Error("纯英文不应被识别为中文")
	}
}

func TestTranslationStatusOf(t *testing.T) {
	cases := []struct {
		name                          string
		titleOK, summaryOK, contentOK bool
		contentChinese               bool
		want                          string
	}{
		{"全部成功", true, true, true, false, TranslationStatusOK},
		{"正文失败", true, true, false, false, TranslationStatusPartial},
		{"摘要失败", true, false, true, false, TranslationStatusPartial},
		{"标题失败", false, true, true, false, TranslationStatusFailed},
		{"原文即中文", true, true, true, true, TranslationStatusOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := translationStatus(c.titleOK, c.summaryOK, c.contentOK, c.contentChinese)
			if got != c.want {
				t.Errorf("translationStatus = %q, 期望 %q", got, c.want)
			}
		})
	}
}
