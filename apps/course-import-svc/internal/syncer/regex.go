package syncer

import "regexp"

// regexpCompileFromYaml 将 YAML 中的 pattern 字符串编译为 *regexp.Regexp
// YAML 里 `\\.` 形式会被 YAML 自动转义成 `\.`，所以在 Go 这里再编译一次即可
func regexpCompileFromYaml(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		// 默认
		return regexp.Compile(`^(?:第[一二三四五六七八九十百]+章|[\d]+[\\.\\s]).+\.md$`)
	}
	return regexp.Compile(pattern)
}
