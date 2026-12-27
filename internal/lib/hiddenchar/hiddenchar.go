package hiddenchar

import (
	"strings"
	"unicode"
)

// Is 找的是显示不出来、模型和编码代理却读得到的字符，它们能把指令藏在看起来正常的文字里。
// 用零宽连接符 U+200D 拼出来的表情也算，因为标准库没有表情的字符表，分不出它是不是夹在两个表情中间。
// 变体选择符能一个字符藏一个字节，只放过 U+FE0E 和 U+FE0F，它们常跟在符号后面，决定显示成文字还是表情。
func Is(r rune) bool {
	switch {
	case unicode.Is(unicode.Cf, r):
		return true
	case unicode.Is(unicode.Variation_Selector, r):
		return r != 0xfe0e && r != 0xfe0f
	}
	return false
}

// 韩文的填充字符和盲文的空白显示出来是一块空白，但 unicode.IsSpace 不认，因为它们算字母和符号。
func Blank(r rune) bool {
	return strings.ContainsRune("\u115f\u1160\u2800\u3164\uffa0", r)
}

func Strip(s string) string {
	return strings.Map(func(r rune) rune {
		if Is(r) || r == 0xfe0e || r == 0xfe0f {
			return -1
		}
		return r
	}, s)
}

// 来自外部的文字原样写进 PostgreSQL 的 text 列时，里面的 NUL 或者不合法的 UTF-8 会让写入失败。
func StripControls(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
}
