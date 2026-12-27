package qq

import (
	"fmt"
	"strconv"
	"strings"

	zerino "github.com/DiheMoe/ZerinoBot"

	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func effortText(sel llm.ModelSelection) string {
	want := string(sel.Effort)
	if want == "" {
		want = "默认"
	}
	if sel.EffectiveEffort == sel.Effort {
		return want
	}
	effective := string(sel.EffectiveEffort)
	if effective == "" {
		effective = "不发送"
	}
	return want + "（实际生效 " + effective + "）"
}

func parseEffort(s string) (agentrules.Effort, bool) {
	if s == "默认" {
		return "", true
	}
	return agentrules.ParseEffort(s)
}

func isEffort(args string) bool {
	_, ok := parseEffort(args)
	return ok
}

func (a *agentCommands) effort(c *zerino.Ctx, _ plugin.Workspace, su *llm.SuperUser) error {
	arg := strings.TrimSpace(c.Route().Args)
	if arg == "" {
		sel, err := su.Selection(c)
		if err != nil {
			return err
		}
		return c.Reply("推理强度：" + effortText(sel) + "\n可选：" + agentrules.EffortList() + "、默认")
	}
	e, ok := parseEffort(arg)
	if !ok {
		return c.Reply("推理强度只能是 " + agentrules.EffortList() + " 或默认")
	}
	sel, err := su.SetEffort(c, e)
	if err != nil {
		return err
	}
	return c.Reply("推理强度已改为 " + effortText(sel) + "。所有群聊和私聊的下一次请求需要重建缓存。")
}

func (a *agentCommands) persona(c *zerino.Ctx, _ plugin.Workspace, su *agent.SuperUser) error {
	text := strings.TrimSpace(c.Route().Args)
	switch text {
	case "":
		current, err := su.Persona(c)
		if err != nil {
			return err
		}
		if current == "" {
			return c.Reply("未设置人设")
		}
		return replyLong(c, "当前人设：\n"+current)
	case "清空":
		text = ""
	}
	if err := su.SetPersona(c, text); err != nil {
		return err
	}
	return c.Reply("人设已更新，各对话在下一次压缩或开始新对话时生效")
}

func isContextLimits(args string) bool {
	fields := strings.Fields(args)
	if len(fields) != 2 {
		return false
	}
	_, err1 := strconv.Atoi(fields[0])
	_, err2 := strconv.Atoi(fields[1])
	return err1 == nil && err2 == nil
}

func (a *agentCommands) contextLimits(c *zerino.Ctx, _ plugin.Workspace, su *agent.SuperUser) error {
	args := strings.Fields(c.Route().Args)
	switch len(args) {
	case 0:
		limit, keep, err := su.ContextLimits(c)
		if err != nil {
			return err
		}
		return c.Reply(fmt.Sprintf("上下文上限 %d token，压缩后保留 %d token", limit, keep))
	case 2:
		limit, err1 := strconv.Atoi(args[0])
		keep, err2 := strconv.Atoi(args[1])
		if err1 != nil || err2 != nil {
			return c.Reply("上限和保留必须是整数，例如“上下文 20000 4000”")
		}
		if err := su.SetContextLimits(c, limit, keep); err != nil {
			return err
		}
		return c.Reply(fmt.Sprintf("上下文上限已改为 %d token，压缩后保留 %d token", limit, keep))
	}
	return c.Reply("用法：\n上下文\n上下文 <上限> <保留>")
}
