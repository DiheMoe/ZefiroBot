package agent

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	DownloadRetentionDays = 7
	DownloadNameRunes     = 80
)

// DownloadName 在名字为空、只有点或者太长时返回 false。
// 不可见的字符要换掉，因为有的会颠倒显示的方向，让 exe 看起来像 pdf。
func DownloadName(name string) (string, bool) {
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	return name, strings.Trim(name, ".") != "" && utf8.RuneCountInString(name) <= DownloadNameRunes
}
