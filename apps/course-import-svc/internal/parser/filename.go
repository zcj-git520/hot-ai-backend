package parser

import (
	"regexp"
	"strconv"
	"strings"
)

// ChapterMeta 从文件名解析的章节顺序和标题候选
type ChapterMeta struct {
	Order  int    // 1-based 章节顺序
	Title  string // 从文件名推断的标题（fallback）
}

// cnNumMap 中文数字映射
var cnNumMap = map[rune]int{
	'一': 1, '二': 2, '三': 3, '四': 4, '五': 5,
	'六': 6, '七': 7, '八': 8, '九': 9, '十': 10,
	'百': 100,
}

// ParseFilenameOrder 从文件名解析章节顺序（中文章 + 阿拉伯数字）
// 支持：
//   "1.xxx.md"   -> 1
//   "第1章.xxx.md" -> 1
//   "第一章.xxx.md"  -> 1
//   "第10章.xxx.md"  -> 10
//   "第零章"        -> 0
// 解析失败返回 -1（保持输入顺序兜底）
func ParseFilenameOrder(fileName string) int {
	base := strings.TrimSuffix(fileName, ".md")
	base = strings.TrimSuffix(base, ".markdown")
	if base == "" {
		return -1
	}
	// 1) 阿拉伯数字开头的 1.xxx / 1_xxx
	reArab := regexp.MustCompile(`^(\d+)`)
	if m := reArab.FindStringSubmatch(base); len(m) >= 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	// 2) 第X章 (X 为阿拉伯数字)
	reCN := regexp.MustCompile(`^第(\d+)章`)
	if m := reCN.FindStringSubmatch(base); len(m) >= 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	// 3) 第[中文数字]+章
	reCNChar := regexp.MustCompile(`^第([一二三四五六七八九十百]+)章`)
	if m := reCNChar.FindStringSubmatch(base); len(m) >= 2 {
		return parseCNNumber(m[1])
	}
	return -1
}

// TitleFromFilename 从文件名提取标题候选（去掉第X章 与 .md）
func TitleFromFilename(fileName string) string {
	base := strings.TrimSuffix(fileName, ".md")
	base = strings.TrimSuffix(base, ".markdown")
	// 移除 第X章 / 第[中]X章
	// Go regexp 不支持 \s，用 [[:space:]] 替代
	reCN := regexp.MustCompile(`^第[\d一二三四五六七八九十百]+章[\.\-[[:space:]]*`)
	base = reCN.ReplaceAllString(base, "")
	reArab := regexp.MustCompile(`^\d+[\.\-[[:space:]]*`)
	base = reArab.ReplaceAllString(base, "")
	base = strings.TrimSpace(base)
	return base
}

// parseCNNumber 把"一二三"等中文数字转为 int
func parseCNNumber(s string) int {
	total := 0
	sec := 0
	for _, r := range s {
		v, ok := cnNumMap[r]
		if !ok {
			continue
		}
		if v == 100 {
			sec = (sec + total) * v
			total = 0
		} else if v == 10 {
			if total == 0 {
				total = 1
			}
			sec += total * v
			total = 0
		} else {
			total += v
		}
	}
	return sec + total
}
