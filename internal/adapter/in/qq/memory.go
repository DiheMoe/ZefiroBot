package qq

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/event"

	"github.com/DiheMoe/ZefiroBot/internal/app/memory"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	memoryCommandHelp       = "用法：\n记忆\n记忆 添加 <内容>\n记忆 删除 <编号>\n记忆 清空\n记忆 关闭\n记忆 开启"
	groupMemoryCommandHelp  = "用法：\n群记忆\n群记忆 添加 <内容>\n群记忆 删除 <编号>"
	globalMemoryCommandHelp = "用法：\n全局记忆\n全局记忆 添加 <内容>\n全局记忆 删除 <编号>"
	viewMemoriesHint        = "可以在私聊中发送“记忆”或在网页上查看"
	optedOutNote            = "\n个人记忆已关闭，发送“记忆 开启”重新开启。"
)

var personMemoryActions = []string{"删除", "清空", "关闭", "开启"}

const confirmWord = "确认"

func memoryAction(args string, actions []string) (action, rest string) {
	args = strings.TrimSpace(args)
	for _, a := range actions {
		if rest, ok := strings.CutPrefix(args, a); ok {
			return a, strings.TrimSpace(rest)
		}
	}
	return "", args
}

// 列表里的编号写成 #3，照抄过来也认。
func memoryID(rest string) (int64, bool) {
	rest = strings.TrimLeft(rest, "#＃")
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil && id > 0
}

// 清空和关闭删掉的记忆不能恢复，所以要和命令名隔开写，这样聊天里恰好说的一句“记忆关闭”不算命令。
func isMemoryArgs(args string) bool {
	action, rest := memoryAction(args, personMemoryActions)
	switch action {
	case "删除":
		_, ok := memoryID(rest)
		return ok
	case "清空", "关闭":
		return false
	}
	return action != "" && rest == ""
}

// 群记忆和全局记忆添加的内容分不清是不是在聊天，所以命令名后面直接接着参数时只认删除。
func isDeleteMemoryArgs(args string) bool {
	action, rest := memoryAction(args, []string{"删除"})
	_, ok := memoryID(rest)
	return action == "删除" && ok
}

// “添加”后面要有空白，否则“群记忆 添加了什么”这样的话会添上一条记忆。
func memoryText(args string) (string, bool) {
	if fields := strings.Fields(args); len(fields) < 2 || fields[0] != "添加" {
		return "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(args), "添加")), true
}

func (a *agentCommands) memory(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor) error {
	args := strings.TrimSpace(c.Route().Args)
	action, rest := memoryAction(args, personMemoryActions)
	id, numbered := memoryID(rest)
	inGroup := workspace.Kind == plugin.Group
	if text, ok := memoryText(args); ok {
		id, err := a.memories.AddMyMemory(c, workspace, actor, senderNickname(c), text)
		if errors.Is(err, agentrules.ErrMemoryOptedOut) {
			return c.Reply("个人记忆已关闭，发送“记忆 开启”重新开启")
		}
		if err != nil {
			return err
		}
		return c.Reply(fmt.Sprintf("已添加个人记忆 #%d", id))
	}
	switch {
	case args == "":
		mine, err := a.memories.MyMemories(c, workspace, actor)
		if err != nil {
			return err
		}
		if !inGroup {
			return replyLong(c, personMemoriesText("你的个人记忆", mine.Memories, mine.OptedOut))
		}
		text := "暂无个人记忆"
		if mine.Count > 0 {
			text = fmt.Sprintf("你有 %d 条个人记忆，%s", mine.Count, viewMemoriesHint)
		}
		if mine.OptedOut {
			text += optedOutNote
		}
		return c.Reply(text)
	case action == "删除" && numbered:
		if err := a.memories.ForgetMemory(c, workspace, actor, agentrules.PersonMemory, id); err != nil {
			return err
		}
		return c.Reply(fmt.Sprintf("已删除记忆 #%d", id))
	case action == "清空" && rest == "":
		mine, err := a.memories.MyMemories(c, workspace, actor)
		if err != nil {
			return err
		}
		if mine.Count == 0 {
			return c.Reply("暂无个人记忆")
		}
		const confirm = "\n如需继续，请发送“记忆 清空 确认”"
		if inGroup {
			return c.Reply(fmt.Sprintf("将删除你在所有群聊和私聊中的 %d 条个人记忆，删除后无法恢复。删除前%s", mine.Count, viewMemoriesHint) + confirm)
		}
		return replyLong(c, personMemoriesText("将删除你在所有群聊和私聊中的以下个人记忆，删除后无法恢复", mine.Memories, false)+confirm)
	case action == "清空" && rest == confirmWord:
		n, err := a.memories.ClearMyMemories(c, actor)
		if err != nil {
			return err
		}
		return c.Reply(fmt.Sprintf("已删除你在所有群聊和私聊中的 %d 条个人记忆", n))
	case action == "关闭" && rest == "":
		return c.Reply("关闭个人记忆将删除你在所有群聊和私聊中的个人记忆，并从聊天记录搜索中删除你的发言，删除后无法恢复。关闭期间不记录你的个人记忆，也不从你的发言中整理记忆。如需继续，请发送“记忆 关闭 确认”")
	case action == "关闭" && rest == confirmWord:
		if err := a.memories.TurnMemoryOff(c, actor); err != nil {
			return err
		}
		return c.Reply("个人记忆已关闭，你在所有群聊和私聊中的个人记忆，以及聊天记录搜索中你的发言均已删除。关闭期间不记录你的个人记忆，也不从你的发言中整理记忆。发送“记忆 开启”重新开启。")
	case action == "开启" && rest == "":
		if err := a.memories.TurnMemoryOn(c, actor); err != nil {
			return err
		}
		return c.Reply("个人记忆已开启")
	}
	return c.Reply(memoryCommandHelp)
}

func (a *agentCommands) groupMemory(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor) error {
	args := strings.TrimSpace(c.Route().Args)
	if args == "" {
		memories, err := a.memories.GroupMemories(c, workspace)
		if err != nil {
			return err
		}
		if len(memories) == 0 {
			return c.Reply("暂无群记忆")
		}
		var b strings.Builder
		b.WriteString("群记忆：")
		for _, m := range memories {
			how := listedName(m.AuthorName) + "添加"
			if m.Source == agentrules.FromDigest {
				how = "从" + listedName(m.AuthorName) + "的发言中自动整理"
			}
			fmt.Fprintf(&b, "\n#%d %s（%s，%s）", m.ID, m.Content, how, m.CreatedAt.In(timezone.Beijing).Format("01-02"))
		}
		return replyLong(c, b.String())
	}
	if text, ok := memoryText(args); ok {
		id, err := a.memories.AddGroupMemory(c, workspace, actor, senderNickname(c), text)
		if err != nil {
			return err
		}
		return c.Reply(fmt.Sprintf("已添加群记忆 #%d", id))
	}
	action, rest := memoryAction(args, []string{"删除"})
	if id, ok := memoryID(rest); action == "删除" && ok {
		if err := a.memories.ForgetMemory(c, workspace, actor, agentrules.GroupMemory, id); err != nil {
			return err
		}
		return c.Reply(fmt.Sprintf("已删除群记忆 #%d", id))
	}
	return c.Reply(groupMemoryCommandHelp)
}

func (a *agentCommands) globalMemory(c *zerino.Ctx, _ plugin.Workspace, su *memory.SuperUser) error {
	args := strings.TrimSpace(c.Route().Args)
	if args == "" {
		memories, err := su.GlobalMemories(c)
		if err != nil {
			return err
		}
		if len(memories) == 0 {
			return c.Reply("暂无全局记忆")
		}
		var b strings.Builder
		b.WriteString("全局记忆：")
		for _, m := range memories {
			fmt.Fprintf(&b, "\n#%d %s（%s）", m.ID, m.Content, m.CreatedAt.In(timezone.Beijing).Format("01-02"))
		}
		return replyLong(c, b.String())
	}
	if text, ok := memoryText(args); ok {
		id, err := su.AddGlobalMemory(c, senderNickname(c), text)
		if err != nil {
			return err
		}
		return c.Reply(fmt.Sprintf("已添加全局记忆 #%d，所有群聊和私聊的下一次请求需要重建缓存", id))
	}
	action, rest := memoryAction(args, []string{"删除"})
	if id, ok := memoryID(rest); action == "删除" && ok {
		if err := su.ForgetGlobalMemory(c, id); err != nil {
			return err
		}
		return c.Reply(fmt.Sprintf("已删除全局记忆 #%d，所有群聊和私聊的下一次请求需要重建缓存", id))
	}
	return c.Reply(globalMemoryCommandHelp)
}

func personMemoriesText(title string, memories []agentrules.Memory, optedOut bool) string {
	var b strings.Builder
	if len(memories) == 0 {
		b.WriteString(title + "：暂无")
	} else {
		b.WriteString(title + "：")
	}
	for _, m := range memories {
		where := kindLabel(m.Workspace.Kind)
		if m.Workspace.Kind == plugin.Group {
			where += " " + plugin.ShortID(m.Workspace.ID)
		}
		fmt.Fprintf(&b, "\n#%d ［%s］", m.ID, where)
		b.WriteString(m.Content + "（" + m.CreatedAt.In(timezone.Beijing).Format("01-02"))
		if m.Source == agentrules.FromDigest {
			b.WriteString("，自动整理")
		}
		if agentrules.PrivateOnly(m) {
			b.WriteString("，仅在私聊中生效")
		}
		b.WriteString("）")
	}
	if optedOut {
		b.WriteString(optedOutNote)
	}
	return b.String()
}

func listedName(name string) string {
	if name = strings.Join(strings.Fields(name), " "); name != "" {
		return name
	}
	return "用户"
}

func senderNickname(c *zerino.Ctx) string {
	m, _ := event.MessageOf(c.Event())
	return m.Author.MemberNickname
}
