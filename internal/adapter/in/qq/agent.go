package qq

import (
	"context"
	"errors"
	"path"
	"strings"
	"unicode/utf8"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/memory"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// Agent 的路由排在所有命令之后，这样命中命令的消息既不交给 Agent，也不进群聊记录。
	agentPriority = 100
	// seeSender 的路由排在所有命令之前，否则命中命令的消息不经过它。
	senderPriority = -100
)

type agentCommands struct {
	pictures *qqmessage.Pictures
	svc      *agent.Service
	llm      *llm.Service
	memories *memory.Service
	members  *member.Service
}

func (r *registrar) registerAgent(svc *agent.Service, llmSvc *llm.Service, memories *memory.Service, members *member.Service) {
	a := &agentCommands{pictures: r.pictures, svc: svc, llm: llmSvc, memories: memories, members: members}
	r.bot.OnMessage().Priority(senderPriority).Continue().Handle(a.seeSender)
	r.bot.OnMessage().Priority(agentPriority).Handle(a.message)
	// Agent 的队列不在收消息的 handler 里处理，因为 ZerinoBot 在一个实例内串行处理同一会话的事件，一轮几分钟会挡住这个人之后的消息。
	// 也不放进 serve 自己的后台工作，否则正在回答的一轮在收到 SIGTERM 的那一刻就被取消，而 ZerinoBot 关停时等事件处理完才取消 Background。
	r.bot.Background(func(ctx context.Context, _ *zerino.Bot) { svc.Run(ctx) })
	r.handle([]string{command.NewConversation}, plugin.NoArgs, a.reset)
	r.handle([]string{command.Stop}, plugin.NoArgs, a.stop)
	superUserCommand(r, []string{command.Model}, plugin.RecognizableArgs(a.isModelArgs), a.llm.SuperUser, a.models)
	superUserCommand(r, []string{compactionCommand.name}, plugin.RecognizableArgs(a.isExtraModelArgs), a.llm.SuperUser, a.extraModel(compactionCommand))
	superUserCommand(r, []string{fallbackCommand.name}, plugin.RecognizableArgs(a.isExtraModelArgs), a.llm.SuperUser, a.extraModel(fallbackCommand))
	superUserCommand(r, []string{command.Price}, plugin.RecognizableArgs(a.startsWithPriceTarget), a.llm.SuperUser, a.prices)
	superUserCommand(r, []string{command.Effort}, recognizedBy(isEffort), a.llm.SuperUser, a.effort)
	// 人设的文字分不清是不是在聊天，所以只有“清空”可以不加空格。
	superUserCommand(r, []string{command.Persona}, recognizedBy(func(args string) bool { return args == "清空" }), a.svc.SuperUser, a.persona)
	superUserCommand(r, []string{command.Context}, recognizedBy(isContextLimits), a.svc.SuperUser, a.contextLimits)
	r.handle([]string{command.Memory}, recognizedBy(isMemoryArgs), a.memory)
	r.handle([]string{command.WorkspaceMemory}, recognizedBy(isDeleteMemoryArgs), a.groupMemory)
	superUserCommand(r, []string{command.GlobalMemory}, recognizedBy(isDeleteMemoryArgs), a.memories.SuperUser, a.globalMemory)
	superUserCommand(r, []string{command.Usage}, recognizedBy(isUsageArgs), a.llm.SuperUser, a.usage)
	superUserCommand(r, []string{command.Budget}, recognizedBy(startsWithBudgetScope), a.llm.SuperUser, a.budgets)
}

// seeSender 不返回错误，否则 OnError 会对这条消息回复“处理失败”。
func (a *agentCommands) seeSender(c *zerino.Ctx) error {
	workspace, actor, ok := callerOf(c)
	if !ok {
		return nil
	}
	m, _ := event.MessageOf(c.Event())
	if err := a.members.SeeMessage(c, workspace, actor, m.Author.MemberNickname, m.Author.Avatar); err != nil {
		c.Logger().WarnContext(c, "记下发消息的人失败", "error", err)
	}
	return nil
}

func (a *agentCommands) message(c *zerino.Ctx) error {
	workspace, actor, ok := callerOf(c)
	if !ok {
		return nil
	}
	m, _ := event.MessageOf(c.Event())
	input, addressed := agentInput(workspace.Kind == plugin.Group, c.IsToMe(), stripTags(c, c.Text()))
	msg := agentrules.Message{Nickname: m.Author.MemberNickname, Text: input, Voices: voicesOf(m.Attachments), Images: imagesOf(m.Attachments), Quote: quoteOf(m), ReplyTo: m.MsgID}
	if msg.Empty() {
		return nil
	}
	if !addressed {
		if err := a.svc.CollectChat(c, workspace, actor, msg); err != nil && !errors.Is(err, agent.ErrDisabled) {
			c.Logger().WarnContext(c, "收集群聊记录失败", "error", err)
		}
		return nil
	}
	err := a.svc.Submit(c, workspace, actor, msg)
	switch {
	case err == nil, errors.Is(err, agent.ErrDisabled):
		return nil
	case errors.Is(err, agent.ErrNoModel):
		if workspace.Kind == plugin.Private && actor.SuperUser {
			return c.Reply("尚未选择模型，请先用“模型”命令选择")
		}
		return nil
	case errors.Is(err, llm.ErrPersonalBudget):
		return c.Reply(llm.PersonalBudgetText)
	case errors.Is(err, llm.ErrGlobalBudget):
		return c.Reply(llm.GlobalBudgetText)
	case errors.Is(err, agent.ErrSilenced), errors.Is(err, llm.ErrBudgetNoticed):
		return nil
	}
	return refuse(c, err)
}

// 语音附件的认法照 QwenPaw 和 openclaw-qqbot，没有实测过。
func voicesOf(attachments []event.Attachment) []string {
	var voices []string
	for _, a := range attachments {
		ext := strings.ToLower(path.Ext(a.Filename))
		if a.ContentType == "voice" || strings.HasPrefix(a.ContentType, "audio/") || ext == ".silk" || ext == ".slk" || ext == ".amr" || a.ASRReferText != "" {
			voices = append(voices, strings.TrimSpace(a.ASRReferText))
		}
	}
	return voices
}

func imagesOf(attachments []event.Attachment) []agentrules.Image {
	var images []agentrules.Image
	for _, url := range imageURLs(attachments) {
		images = append(images, agentrules.Image{DownloadURL: url})
	}
	return images
}

// 被引用的正文里的 @ 标记分不清是平台写的还是用户手打的，所以和表情一起去掉。
func quoteOf(m *event.Message) *agentrules.Quote {
	e := quotedMessage(m)
	_, text := plugin.Mentions(withoutFaces(e.Content))
	q := agentrules.Quote{Text: strings.TrimSpace(text), Voices: voicesOf(e.Attachments), Images: imagesOf(e.Attachments)}
	if q.Empty() {
		return nil
	}
	return &q
}

// 没有引用消息时返回零值。
func quotedMessage(m *event.Message) event.MsgElement {
	if ref := m.MessageScene.RefMsgIdx(); ref != "" {
		for _, e := range m.Elements {
			if e.MsgIdx == ref {
				return e
			}
		}
	}
	return event.MsgElement{}
}

func agentInput(group, toMe bool, text string) (string, bool) {
	lead, rest, hashed := cutPoundSign(text)
	if !group || (toMe && hashed) {
		return strings.TrimSpace(lead + rest), true
	}
	return text, false
}

func cutPoundSign(text string) (lead, rest string, ok bool) {
	i := strings.IndexAny(text, "#＃")
	if i < 0 {
		return "", text, false
	}
	if _, other := plugin.Mentions(text[:i]); strings.TrimSpace(other) != "" {
		return "", text, false
	}
	_, size := utf8.DecodeRuneInString(text[i:])
	return text[:i], text[i+size:], true
}

// 命令的回复里有用户写的、平台或者服务商给的文字，所以要让平台的标签失效。
func replyLong(c *zerino.Ctx, text string) error {
	parts, _ := qqmessage.SplitReply(message.EscapeTags(text), qqmessage.ReplyParts)
	for _, part := range parts {
		if err := c.Reply(part); err != nil {
			return err
		}
	}
	return nil
}

func (a *agentCommands) reset(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor) error {
	stopped, err := a.svc.Reset(c, workspace, actor)
	switch {
	case errors.Is(err, agent.ErrDisabled):
		return nil
	case err != nil:
		return err
	case stopped:
		return c.Reply("已停止当前回答，并开始新对话")
	}
	return c.Reply("已开始新对话")
}

func (a *agentCommands) stop(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor) error {
	err := a.svc.Stop(c, workspace, actor)
	switch {
	case errors.Is(err, agent.ErrDisabled):
		return nil
	case err != nil:
		return err
	}
	return c.Reply("已停止当前回答")
}
