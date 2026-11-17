package parser

import (
	"regexp"
	"strings"
)

// ParsedChapter 章节解析结果
type ParsedChapter struct {
	Title         string        // 提取的标题（H1）
	Body          string        // 主体 markdown（保留 H1 完整文本，让前端完整渲染）
	ExternalLinks []ExternalLink
}

// ExternalLink 解析后的外部链接
type ExternalLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

var (
	reH1       = regexp.MustCompile(`(?m)^#\s+(.+?)\s*$`)
	reExternal = regexp.MustCompile(`(?m)^\s*-\s+\[(.+?)\]\((.+?)\)\s*$`)
)

// ParseChapter 解析单个 markdown 章节
//   body: 完整 markdown
//   titleFallback: 当 H1 缺失时使用的兜底标题
//   externalMarker: 外部链接段起始标记，如 "## 外部链接"；"none" 表示不解析
func ParseChapter(body, titleFallback, externalMarker string) ParsedChapter {
	out := ParsedChapter{Body: body, Title: titleFallback}
	if m := reH1.FindStringSubmatch(body); len(m) >= 2 {
		out.Title = strings.TrimSpace(m[1])
	}
	if externalMarker != "" && externalMarker != "none" {
		out.ExternalLinks = extractExternalLinks(body, externalMarker)
	}
	return out
}

// extractExternalLinks 在 marker 段后的所有 "- [title](url)" 列表项
func extractExternalLinks(body, marker string) []ExternalLink {
	idx := strings.Index(body, marker)
	if idx == -1 {
		return nil
	}
	tail := body[idx+len(marker):]
	// 取到下一个 H2（## ）为止
	if next := reH2Index(tail); next >= 0 {
		tail = tail[:next]
	}
	var out []ExternalLink
	for _, m := range reExternal.FindAllStringSubmatch(tail, -1) {
		if len(m) >= 3 {
			out = append(out, ExternalLink{Title: strings.TrimSpace(m[1]), URL: strings.TrimSpace(m[2])})
		}
	}
	return out
}

var reH2 = regexp.MustCompile(`(?m)^##\s+`)

func reH2Index(s string) int {
	loc := reH2.FindStringIndex(s)
	if loc == nil {
		return -1
	}
	return loc[0]
}
