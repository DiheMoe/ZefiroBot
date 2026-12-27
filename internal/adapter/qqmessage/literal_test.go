package qqmessage

import (
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestPlainTextThatHasToGoOutAsMarkdownShowsItsSymbolsInsteadOfFormatting(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"link", "[点我](https://x.com/a)", "［点我］(https://x.com/a)"},
		{"image", "![图 #20px #20px](https://x.com/a.png)", "!［图 #20px #20px］(https://x.com/a.png)"},
		{"reference link", "[点我][1]\n[1]: https://x.com", "［点我］［1］\n［1］: https://x.com"},
		{"link hidden after an address", "https://x.com/[点我](https://y.com)", "https://x.com/［点我］(https://y.com)"},
		{"brackets that make no link", "iPhone[256G]", "iPhone[256G]"},
		{"brackets in an address", "https://x.com/?id[]=1", "https://x.com/?id[]=1"},
		{"bold and italic", "**粗** *斜* 3*4*5", "＊＊粗＊＊ ＊斜＊ 3＊4＊5"},
		{"italic with underscores", "_斜_ __init__ a _b_", "＿斜＿ ＿＿init＿＿ a ＿b＿"},
		{"underscores inside words", "snake_case 中_文 a__b", "snake_case 中_文 a__b"},
		{"addresses", "看https://x.com/a_b/_c_?q=*~~1~~&d=2#e。", "看https://x.com/a_b/_c_?q=*~~1~~&d=2#e。"},
		{"strikethrough", "~~划掉~~ ~划掉~", "～～划掉～～ ～划掉～"},
		{"tildes in one place", "明天见~~~", "明天见~~~"},
		{"code", "`ls` 和 ```", "｀ls｀ 和 ｀｀｀"},
		{"tilde fence", "~~~\n代码", "～～～\n代码"},
		{"headings", "# 一\n ## 二\n#话题#", "＃ 一\n ＃＃ 二\n＃话题#"},
		{"underlined headings", "一\n===\n二\n-", "一\n＝＝＝\n二\n－"},
		{"quotes", "> 引用\n>> 两层", "＞ 引用\n＞＞ 两层"},
		{"rules", "---\n- - -\n***\n___", "－－－\n－ - -\n＊＊＊\n＿＿＿"},
		{"lists", "- 买菜\n+ 做饭\n* 洗碗\n3. 扫地\n5) 倒垃圾", "－ 买菜\n＋ 做饭\n＊ 洗碗\n3． 扫地\n5） 倒垃圾"},
		{"table", "| 名字 | 数量 |\n| --- | :-: |\n| 苹果 | 3 |", "| 名字 | 数量 |\n| －－－ | :－: |\n| 苹果 | 3 |"},
		{"markers in the middle of a line or before a word", "C# 5 > 3 = 对 - 是\n-5 度 +1 3.5 2026.", "C# 5 > 3 = 对 - 是\n-5 度 +1 3.5 2026."},
		{"HTML", "<b>粗</b> <https://x.com/a_b>", "＜b>粗＜/b> ＜https://x.com/a_b>"},
		{"entities", "&lt; &#64; AT&T", "＆lt; ＆＃64; AT&T"},
		{"backslashes", `¯\_(ツ)_/¯ C:\Users`, `¯＼＿(ツ)＿/¯ C:\Users`},
		{"platform tags", "<qqbot-at-everyone /> <@A>", "＜qqbot-at-everyone /> ＜@A>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := TextMessage(plugin.Group, []string{"A"}, tt.text, false)
			if want := `<qqbot-at-user id="A" /> ` + tt.want; m.Markdown != want {
				t.Fatalf("Markdown = %q, want %q", m.Markdown, want)
			}
		})
	}
}
