package qqmessage

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/lib/markdown"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// 一条 QQ 消息最多 2000 个字。
	MessageLimit = 2000
	// 官方文档写的是私聊和群里一条消息都最多被动回复 5 次，次数的上限没有实测的记录。
	// 带话的回答用的是 ReplyParts 之外的那一次，ReplyParts 改大以后它可能因为次数用完被拒收。
	ReplyParts = 4
	// 收到一条消息以后只能在 60 分钟内被动回复它，实测群消息 61 分钟后已经回复不了。
	ReplyWindow = 60 * time.Minute
)

// 契约许诺的比 QQ 做得到的多时，这里编译不过。
// 一个回复里的每张图片单独占一条，另外至少留一条给文字。
const (
	_ = uint(MessageLimit - plugin.MessageTextLimit)
	_ = uint(ReplyParts - 1 - plugin.ReplyImageLimit)
)

// 第二个返回值为 true 表示 limit 条消息放不下，后面的部分省略了。
func SplitReply(text string, limit int) ([]string, bool) {
	rest := strings.TrimSpace(text)
	var parts []string
	for rest != "" {
		room := MessageLimit
		last := len(parts) == limit-1
		if last && utf8.RuneCountInString(rest) > room {
			room -= utf8.RuneCountInString("\n" + omittedNote(utf8.RuneCountInString(rest)))
		}
		var part string
		part, rest, _ = markdown.Cut(rest, room)
		if last && rest != "" {
			return append(parts, part+"\n"+omittedNote(utf8.RuneCountInString(rest))), true
		}
		parts = append(parts, part)
	}
	return parts, false
}

// 调用方按切分前的剩余字数预留位置，切分后 left 只会更小，提示不会更长。
func omittedNote(left int) string {
	return fmt.Sprintf("（回复过长，已省略后续约 %d 字，可以继续提问查看）", (left+99)/100*100)
}

// 只有群里能 @ 人，私聊里忽略 mentions。
// @ 只在 Markdown 消息里有效，所以群里有 mentions 时总是按 Markdown 发，asMarkdown 为 false 时让 text 仍然按原样显示。
func TextMessage(kind plugin.WorkspaceKind, mentions []string, text string, asMarkdown bool) *message.Message {
	var parts []string
	if kind == plugin.Group {
		for _, id := range mentions {
			parts = append(parts, message.AtUser(id))
		}
	}
	text = message.EscapeTags(text)
	if !asMarkdown && len(parts) > 0 {
		text = markdown.Literal(text)
	}
	content := strings.Join(append(parts, text), " ")
	if asMarkdown || len(parts) > 0 {
		return message.Markdown(content)
	}
	return message.Text(content)
}
