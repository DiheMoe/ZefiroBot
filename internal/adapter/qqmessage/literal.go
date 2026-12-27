package qqmessage

import (
	"regexp"
	"strings"
)

// 三组依次是行首的标记和行内的符号、方括号、波浪号，方括号只在有链接的写法时换，波浪号只在成对时换。
// 不在组里的是网址和带下划线的词，它们整个跳过，因为换了符号的网址打不开，夹在词里的下划线本来就不排版。
// 网址里不算方括号和尖括号，否则紧跟在网址后面的链接会跟着跳过。
var markup = regexp.MustCompile(`(?m)` + strings.Join([]string{
	`https?://[!-;=?-Z^_a-z{|}~]+`,
	`[\pL\pN]+(?:_+[\pL\pN]+)+`,
	`(` + strings.Join([]string{
		`^[ \t]*(?:#+|>+|~{3,}|[-+](?:[ \t]|$)|[0-9]+[.)](?:[ \t]|$)|[-=|:][-=|: \t]*$)`,
		"[*_`<]",
		`\\[[:punct:]]`,
		`&#?[0-9A-Za-z]+;`,
	}, "|") + `)`,
	`([\[\]])`,
	`(~+)`,
}, "|"))

var (
	linkSyntax   = regexp.MustCompile(`\][(\[:]`)
	tildesPaired = regexp.MustCompile(`~[^~]+~`)
)

// 会被 Markdown 排版的符号换成全角的，不在前面加反斜杠，因为没有实测过 QQ 认不认反斜杠转义。
func Literal(text string) string {
	replaced := []bool{true, linkSyntax.MatchString(text), tildesPaired.MatchString(text)}
	var b strings.Builder
	last := 0
	for _, m := range markup.FindAllStringSubmatchIndex(text, -1) {
		for i, replace := range replaced {
			start, end := m[2*i+2], m[2*i+3]
			if start < 0 || !replace {
				continue
			}
			b.WriteString(text[last:start])
			b.WriteString(strings.Map(fullWidth, text[start:end]))
			last = end
		}
	}
	return b.String() + text[last:]
}

func fullWidth(r rune) rune {
	if strings.ContainsRune("#>~-+=.)*_`<\\&[]", r) {
		return r - '!' + '！'
	}
	return r
}
