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

// DownloadName 在名字为空或者太长时返回 false。
// 文件名是链接的最后一段，所以换掉在网址里有特殊含义的字符，编码以后有的反向代理也会拒绝它们。
// 不可见的字符也换掉，因为有的会颠倒显示的方向，让 exe 看起来像 pdf。
func DownloadName(name string) (string, bool) {
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || strings.ContainsRune(`/\?#%;+`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.TrimLeft(name, ".")
	return name, name != "" && utf8.RuneCountInString(name) <= DownloadNameRunes
}
