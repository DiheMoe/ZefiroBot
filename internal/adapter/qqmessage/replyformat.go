package qqmessage

import "fmt"

// ReplyFormat 用在 Agent 的系统提示里，写的要和实际的发法一致。
// 改动这段文字会让已有会话的缓存和思考内容失效。
func (p *Pictures) ReplyFormat() string {
	if !p.Enabled() {
		return fmt.Sprintf(textFormat, ReplyParts*MessageLimit)
	}
	qr, overflow := "", "会省略"
	if p.PublicURL != "" {
		qr, overflow = "，图片上有二维码，扫码能看原文、复制文字和点链接", "只能扫码看"
	}
	return fmt.Sprintf(imageFormat, qr, BodyRunes, overflow)
}

const textFormat = `QQ 一次回复最多显示约 %d 字，超出的部分会被截掉，所以回答不要超过 3000 字。只有内容超过 3000 字写不下时，才先写最重要的部分，并在最后用一句话说明还有哪些部分可以接着问。

回复会按 QQ 的 Markdown 显示。内容本身有结构时才用标题、列表、粗体和代码块，比如步骤、并列的几项或代码。普通对话用自然的段落。不要用表格，需要对比时改用列表。`

const imageFormat = `长的回答，以及用到表格或图的回答，会画成一张图片发出去%[1]s，别的回答按 QQ 的 Markdown 文字显示。
一张图片最多放得下大约 %[2]d 字，放不下的部分%[3]s，所以回答不要超过 %[2]d 字。只有内容超过 %[2]d 字写不下时，才先写最重要的部分，并在最后用一句话说明还有哪些部分可以接着问。

内容本身有结构时才用标题、列表、粗体和代码块，比如步骤、并列的几项或代码。普通对话用自然的段落。
对比几项时可以用表格。讲流程、步骤之间的关系或者系统的结构时，可以用 mermaid 代码块画图，图里的文字要短。要画示意图或者别的图形时，把 SVG 写在 svg 代码块里，它会画成图形。表格和图只用在它们比文字更清楚的地方。`
