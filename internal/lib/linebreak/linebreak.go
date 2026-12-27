package linebreak

import "unicode"

// 控制字符可能被客户端显示成换行，也可能什么也不显示，U+2028 和 U+2029 是 Unicode 的行分隔符和段分隔符。
func Is(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}
