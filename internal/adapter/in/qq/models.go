package qq

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
	renderrules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	keyUnreadableText = "该服务商的 API Key 解密失败，请在网页管理界面的“模型”页重新填写"
	modelsMore        = "部分模型未显示，发送“模型 <服务商>”查看单个服务商"
)

func selectionText(sel llm.ModelSelection) string {
	if sel.Model == "" {
		return "未选择模型"
	}
	return fmt.Sprintf("%s 的 %s，推理强度 %s", sel.Provider, sel.Model, effortText(sel))
}

func (a *agentCommands) hasProvider(ctx context.Context, actor plugin.Actor, name string) (bool, error) {
	su, err := a.llm.SuperUser(actor)
	if err != nil {
		return false, err
	}
	views, err := su.Providers(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(views, func(v llm.ProviderView) bool { return v.Name == name }), nil
}

// 两段时第二段要像模型标识，否则“模型官方 好像挂了”这样的话会把所有工作区的模型换掉。
func (a *agentCommands) isModelArgs(ctx context.Context, call plugin.Call) (bool, error) {
	fields := strings.Fields(call.Args)
	if len(fields) == 0 || len(fields) > 2 || len(fields) == 2 && !looksLikeModelID(fields[1]) {
		return false, nil
	}
	return a.hasProvider(ctx, call.Actor, fields[0])
}

// 至少要有一个字母，否则“666”这样的话也算模型标识。
func looksLikeModelID(s string) bool {
	letter := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			letter = true
		case r >= '0' && r <= '9', strings.ContainsRune(".:_/@-", r):
		default:
			return false
		}
	}
	return letter
}

func (a *agentCommands) models(c *zerino.Ctx, workspace plugin.Workspace, su *llm.SuperUser) error {
	args := strings.Fields(c.Route().Args)
	switch len(args) {
	case 0, 1:
		provider := ""
		if len(args) == 1 {
			provider = args[0]
		}
		lists, sel, err := su.Models(c, provider)
		if err != nil {
			return err
		}
		if len(lists) == 0 {
			return c.Reply("暂无服务商，请在网页管理界面的“模型”页添加")
		}
		doc, text := modelsView(lists, sel)
		draw := func() ([]byte, error) { return a.pictures.Fitted(c, doc, modelsMore) }
		if done, err := replyImage(c, a.pictures, workspace, draw, "模型列表发不成图片，改发文字"); done {
			return err
		}
		return replyLong(c, text)
	case 2:
		sel, err := su.SelectModel(c, llm.MainModel, args[0], args[1])
		if err != nil {
			return err
		}
		text := "已选择 " + selectionText(sel) + "。所有群聊和私聊的下一次请求需要重建缓存。"
		if !sel.Verified {
			text += "\n无法向服务商验证该模型，推理强度将原样发送。"
		}
		return c.Reply(message.EscapeTags(text + unpricedText(sel.ChosenModel, sel.HasBudget)))
	}
	return c.Reply("用法：\n模型\n模型 <服务商>\n模型 <服务商> <模型>")
}

func unpricedText(m llm.ChosenModel, budgeted bool) string {
	if m.PriceSource.Priced() {
		return ""
	}
	text := "\n该模型未手动设置价格，已拉取的 models.dev 数据中也没有它的价格，请用“价格”命令设置。"
	if budgeted {
		text += unpricedNote
	}
	return text
}

type extraModelCommand struct {
	use   llm.ModelUse
	name  string
	unset string
	usage string
}

var (
	compactionCommand = extraModelCommand{
		use:   llm.CompactionModel,
		name:  command.CompactionModel,
		unset: "未设置压缩模型，压缩时使用主模型",
		usage: "用法：\n压缩模型\n压缩模型 <服务商> <模型>\n压缩模型 清除\n压缩模型用于将较早的对话写成摘要，可以选择价格较低的模型。设置后，对话闲置一段时间也会压缩。对话超过上限需要压缩时，如果超出它的上下文窗口或它未能生成摘要，该次压缩使用主模型",
	}
	fallbackCommand = extraModelCommand{
		use:   llm.FallbackModel,
		name:  command.FallbackModel,
		unset: "未设置备用模型，主模型暂时不可用时回答失败",
		usage: "用法：\n备用模型\n备用模型 <服务商> <模型>\n备用模型 清除\n主模型过载、出错、无法连接或被限流时，本轮回答改用备用模型，下一轮仍先使用主模型。API Key 有误或服务商账户达到消费上限时不切换",
	}
)

func (e extraModelCommand) of(sel llm.ModelSelection) llm.ChosenModel {
	if e.use == llm.CompactionModel {
		return sel.Compaction
	}
	return sel.Fallback
}

func (e extraModelCommand) text(sel llm.ModelSelection) string {
	m := e.of(sel)
	if m.Model == "" {
		return e.unset
	}
	return e.name + "：" + m.Provider + " 的 " + m.Model
}

func (a *agentCommands) isExtraModelArgs(ctx context.Context, call plugin.Call) (bool, error) {
	fields := strings.Fields(call.Args)
	switch {
	case len(fields) == 1:
		return fields[0] == "清除", nil
	case len(fields) != 2 || !looksLikeModelID(fields[1]):
		return false, nil
	}
	return a.hasProvider(ctx, call.Actor, fields[0])
}

func (a *agentCommands) extraModel(e extraModelCommand) func(*zerino.Ctx, plugin.Workspace, *llm.SuperUser) error {
	return func(c *zerino.Ctx, _ plugin.Workspace, su *llm.SuperUser) error {
		args := strings.Fields(c.Route().Args)
		switch {
		case len(args) == 0:
			sel, err := su.Selection(c)
			if err != nil {
				return err
			}
			return c.Reply(message.EscapeTags(e.text(sel)) + "\n" + e.usage)
		case len(args) == 1 && args[0] == "清除":
			if _, err := su.ClearModel(c, e.use); err != nil {
				return err
			}
			return c.Reply("已清除。" + e.unset)
		case len(args) == 2:
			sel, err := su.SelectModel(c, e.use, args[0], args[1])
			if err != nil {
				return err
			}
			text := "已选择。" + e.text(sel)
			if !e.of(sel).Verified {
				text += "\n无法向服务商验证该模型，其上下文窗口、输出上限和推理强度按未知处理。"
			}
			return c.Reply(message.EscapeTags(text + unpricedText(e.of(sel), sel.HasBudget)))
		}
		return c.Reply(e.usage)
	}
}

func modelsView(lists []llm.ModelList, sel llm.ModelSelection) (renderrules.Document, string) {
	var md, text strings.Builder
	text.WriteString("当前：" + selectionText(sel))
	manual := false
	for i, l := range lists {
		if i > 0 {
			md.WriteString("\n\n")
		}
		md.WriteString("## " + literal(l.Provider) + "\n\n")
		text.WriteString("\n\n" + l.Provider + "：")
		var problem string
		switch {
		case errors.Is(l.Err, llm.ErrKeyUnreadable):
			problem = "未查询，" + keyUnreadableText
		case l.Err != nil:
			problem = "查询失败，原因见日志"
		case len(l.Models) == 0:
			problem = "暂无模型"
		}
		if problem != "" {
			md.WriteString(literal(problem))
			text.WriteString(problem)
			continue
		}
		md.WriteString("| 模型 | 输入 | 输出 | 缓存读取 | 缓存写入 |\n|---|---:|---:|---:|---:|")
		for j, m := range l.Models {
			if j == llm.MaxPricedModels {
				more := fmt.Sprintf("另有 %d 个未列出", len(l.Models)-j)
				md.WriteString("\n\n" + more)
				text.WriteString("\n" + more)
				break
			}
			name := literal(m.ID)
			if l.Provider == sel.Provider && m.ID == sel.Model {
				name = "**" + name + "**"
			}
			if m.Source == llm.PricedManually {
				name += " \\*"
				manual = true
			}
			r := m.Price
			cells := []string{"—", "—", "—", "—"}
			if m.Source.Priced() {
				cells = []string{r.Input.Exact(), r.Output.Exact(), r.CacheRead.Exact(), r.CacheWrite.Exact()}
			}
			fmt.Fprintf(&md, "\n| %s | %s |", name, strings.Join(cells, " | "))
			text.WriteString("\n" + m.ID)
		}
	}
	footer := "价格单位为美元每百万 token，缓存写入按 5 分钟缓存计，粗体为当前模型"
	if manual {
		footer += "，带 * 的为手动设置的价格"
	}
	return renderrules.Document{Title: "模型", Subtitle: "当前：" + selectionText(sel), Footer: footer, Body: md.String()}, text.String()
}
