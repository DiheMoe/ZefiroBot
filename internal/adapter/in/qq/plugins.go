package qq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/api"
	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/flow"
	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/plugincall"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const failureText = "处理失败，请稍后再试"

type registrar struct {
	bot      *zerino.Bot
	access   *pluginaccess.Service
	pictures *qqmessage.Pictures
	flows    *flow.Engine
	names    map[string]bool
}

// 命令不能重名，因为 ZerinoBot 只把消息交给先注册的那条路由，后注册的永远收不到。
// 一个命令名也不能是另一个的开头，因为短的命令名可以直接接参数而长的不可以时，长的命令名直接接着参数的写法会被读成短的命令名加参数。
func (r *registrar) claim(names []string) {
	for _, n := range names {
		if strings.HasPrefix(n, "/") {
			panic(fmt.Sprintf("命令 %q 不能以 / 开头，/ 是命令前缀", n))
		}
		for claimed := range r.names {
			if strings.HasPrefix(n, claimed) || strings.HasPrefix(claimed, n) {
				panic(fmt.Sprintf("命令 %q 和 %q 重名，或者一个是另一个的开头", n, claimed))
			}
		}
		r.names[n] = true
	}
}

type callHandler func(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor) error

func (r *registrar) handle(names []string, kind plugin.CommandKind, h callHandler) {
	r.command(names, kind, false, passOnRefusals(h))
}

func superUserCommand[T any](r *registrar, names []string, kind plugin.CommandKind, gate func(plugin.Actor) (*T, error), h func(c *zerino.Ctx, workspace plugin.Workspace, su *T) error) {
	r.command(names, kind, true, passOnRefusals(func(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor) error {
		su, err := gate(actor)
		if err != nil {
			return err
		}
		return h(c, workspace, su)
	}))
}

// h 要在判断使用权限和工作区以后才回复和改动数据，否则消息交给后面的路由时，这条命令已经做了一半。
func passOnRefusals(h callHandler) callHandler {
	return func(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor) error {
		err := h(c, workspace, actor)
		if passOn(c, err) {
			return zerino.SkipRoute
		}
		return err
	}
}

func (r *registrar) route(names []string, takesArgs, takesGluedArgs bool) *zerino.Matcher {
	r.claim(names)
	route := r.bot.OnCommand(names...)
	switch {
	case !takesArgs:
		route.Rules(bare)
	case takesGluedArgs:
		route.AllowNoSpace()
	}
	return route
}

// 命令名后面直接接着参数的消息可能是在聊天，所以发消息的人不能在这里用这条命令时不回复，把消息交给后面的路由。
// superUserOnly 为 true 时不为别人的这种消息调用 recognize，因为 recognize 可能要查存储。
func (r *registrar) command(names []string, kind plugin.CommandKind, superUserOnly bool, h callHandler) {
	recognize := kind.Recognizer()
	r.route(names, kind.TakesArgs(), recognize != nil).Handle(func(c *zerino.Ctx) error {
		workspace, actor, ok := callerOf(c)
		if !c.Route().NoSpace {
			if !ok {
				return nil
			}
			return refuse(c, h(c, workspace, actor))
		}
		if !ok || superUserOnly && !actor.SuperUser {
			return zerino.SkipRoute
		}
		ok, err := recognize(c, plugin.Call{Workspace: workspace, Actor: actor, Args: c.Route().Args, Mentioned: mentioned(c)})
		if err != nil {
			return err
		}
		if !ok {
			return zerino.SkipRoute
		}
		return refuse(c, h(c, workspace, actor))
	})
}

func passOn(c *zerino.Ctx, err error) bool {
	return c.Route().NoSpace && accessrules.Refused(err)
}

func messageOf(c *zerino.Ctx, text string) (plugincall.Message, bool) {
	workspace, actor, ok := callerOf(c)
	if !ok {
		return plugincall.Message{}, false
	}
	m, _ := event.MessageOf(c.Event())
	return plugincall.Message{Workspace: workspace, Actor: actor, Args: stripTags(c, text), ReplyTo: m.MsgID, ReplyAt: time.Now(), Images: imageURLs(m.Attachments), QuotedImages: imageURLs(quotedMessage(m).Attachments), Mentioned: mentioned(c)}, true
}

func mentioned(c *zerino.Ctx) []string {
	var openids []string
	for _, m := range c.MentionedMembers() {
		openids = append(openids, m.MemberOpenID)
	}
	return openids
}

func bare(c *zerino.Ctx) bool { return c.Route().Args == "" }

func recognizedBy(ok func(args string) bool) plugin.CommandKind {
	return plugin.RecognizableArgs(func(_ context.Context, call plugin.Call) (bool, error) {
		return ok(call.Args), nil
	})
}

func firstField(args string) string {
	if fields := strings.Fields(args); len(fields) > 0 {
		return fields[0]
	}
	return ""
}

func (r *registrar) registerPlugin(p plugincall.Plugin) {
	for _, cmd := range p.Commands() {
		run := func(c *zerino.Ctx, m plugincall.Message) (bool, error) {
			reply, claimed, err := cmd.Run(c, m, c.Route().NoSpace)
			if err != nil || !claimed {
				return claimed, err
			}
			return true, r.send(c, m.Workspace, reply)
		}
		if dialog, ok := cmd.Dialog(); ok {
			run = r.startDialog(dialog)
		}
		r.route(cmd.Names(), cmd.TakesArgs(), cmd.TakesGluedArgs()).Handle(func(c *zerino.Ctx) error {
			m, ok := messageOf(c, c.Route().Args)
			if !ok {
				return zerino.SkipRoute
			}
			claimed, err := run(c, m)
			switch {
			case err != nil:
				return refuse(c, err)
			case !claimed:
				return zerino.SkipRoute
			}
			return nil
		})
	}
	if p.TakesPresses() {
		r.registerPress(p)
	}
	if p.HasMatch() {
		r.registerMatch(p)
	}
}

// 插件匹配整条消息的路由排在所有命令之后、Agent 之前，这样命令先认领消息，插件认领了的消息也不进群聊记录。
const matchPriority = 50

func (r *registrar) registerMatch(p plugincall.Plugin) {
	r.bot.OnMessage().Priority(matchPriority).Handle(func(c *zerino.Ctx) error {
		m, ok := messageOf(c, c.Text())
		if !ok {
			return zerino.SkipRoute
		}
		reply, claimed, err := p.Match(c, m)
		if err != nil {
			c.Logger().WarnContext(c, "插件匹配消息失败", "plugin", p.ID(), "error", err)
			return zerino.SkipRoute
		}
		if !claimed {
			return zerino.SkipRoute
		}
		return r.send(c, m.Workspace, reply)
	})
}

// 要回复时不在这里回应点击，处理函数返回以后 ZerinoBot 会按成功或失败回应，这样回复总在回应前面。
func (r *registrar) registerPress(p plugincall.Plugin) {
	prefix := qqmessage.PluginButtonData(p.ID(), "")
	zerino.On[*event.Interaction](r.bot).Handle(func(c *zerino.Ctx, e *event.Interaction) error {
		data, ok := strings.CutPrefix(e.Data.Resolved.ButtonData, prefix)
		if !ok {
			return zerino.SkipRoute
		}
		workspace, actor, known := callerOf(c)
		if !known {
			return nil
		}
		respond := func(code api.InteractionCode) {
			if err := c.RespondInteraction(code); err != nil {
				c.Logger().WarnContext(c, "回应按钮的点击失败", "error", err)
			}
		}
		reply, usable, err := p.Press(c, plugin.Press{Workspace: workspace, Actor: actor, Data: data})
		switch {
		case errors.Is(err, plugin.ErrAlreadyDone):
			respond(api.InteractionDuplicate)
			return nil
		case err != nil:
			return err
		case !usable:
			respond(api.InteractionFailed)
			return nil
		}
		return r.send(c, workspace, reply)
	})
}

// QQ 的一条消息只能是文字、Markdown 和图片里的一种，所以文字和每张图片各发一条。
func (r *registrar) send(c *zerino.Ctx, workspace plugin.Workspace, reply plugin.Reply) error {
	parts := len(reply.Images)
	if sendsText(workspace, reply) {
		parts++
	}
	if parts > qqmessage.ReplyParts {
		return fmt.Errorf("回复有 %d 条消息，一个回复最多 %d 条", parts, qqmessage.ReplyParts)
	}
	if err := r.sendText(c, workspace, reply, qqmessage.ReplyParts-len(reply.Images)); err != nil {
		return err
	}
	for _, image := range reply.Images {
		if _, err := c.ReplyMessage(message.ImageData(imageFileName(image.ContentType), image.Data)); err != nil {
			return fmt.Errorf("发送图片：%w", err)
		}
	}
	return nil
}

// 群里没有文字、只 @ 人的回复也要发，例如问答的回答只有 @ 的时候。
func sendsText(workspace plugin.Workspace, reply plugin.Reply) bool {
	return reply.Text != "" || workspace.Kind == plugin.Group && len(reply.Mentions) > 0
}

func (r *registrar) sendText(c *zerino.Ctx, workspace plugin.Workspace, reply plugin.Reply, limit int) error {
	if !sendsText(workspace, reply) {
		return nil
	}
	if reply.HTML != "" {
		draw := func() ([]byte, error) { return r.pictures.HTML(c, reply.HTML) }
		if done, err := replyImage(c, r.pictures, workspace, draw, "插件的回复发不成图片，改发文字"); done {
			return err
		}
	}
	texts, _ := qqmessage.SplitReply(reply.Text, limit)
	if len(texts) == 0 {
		texts = []string{""}
	}
	for i, text := range texts {
		mentions := reply.Mentions
		if i > 0 {
			mentions = nil
		}
		if _, err := c.ReplyMessage(qqmessage.TextMessage(workspace.Kind, mentions, text, reply.Markdown)); err != nil {
			return err
		}
	}
	return nil
}

func refuse(c *zerino.Ctx, err error) error {
	if text, ok := refusalText(err); ok {
		return c.Reply(message.EscapeTags(text))
	}
	return err
}

// 没有种类的错误不翻译，因为它的文字里可能有内网地址这类内部原因，不能回到群里。
func refusalText(err error) (string, bool) {
	var denied *plugin.Denied
	if errors.As(err, &denied) {
		return denied.Error(), true
	}
	if _, ok := refusal.KindOf(err); !ok {
		return "", false
	}
	switch {
	case errors.Is(err, llm.ErrKeyUnreadable):
		return keyUnreadableText, true
	case errors.Is(err, accessrules.ErrPrivateOnly):
		return "该命令仅限私聊使用", true
	case errors.Is(err, accessrules.ErrGroupOnly):
		return "该命令仅限群聊使用", true
	case errors.Is(err, pluginaccess.ErrNoPlugin):
		return unknownPluginText, true
	case errors.Is(err, agent.ErrBusy):
		return "正在回复，请稍后再试", true
	}
	return err.Error(), true
}

func OnError() func(*zerino.Ctx, error) {
	return func(c *zerino.Ctx, err error) {
		level, attrs := slog.LevelWarn, []any{"error", err}
		if p, ok := errors.AsType[*zerino.PanicError](err); ok {
			level, attrs = slog.LevelError, []any{"error", fmt.Sprintf("%v: %v", zerino.ErrPanic, p.Value), "stack", string(p.Stack)}
		}
		if pe, ok := errors.AsType[*plugincall.PluginError](err); ok {
			attrs = append(attrs, "plugin", pe.Plugin)
		}
		c.Logger().Log(c, level, "处理事件失败", attrs...)
		if err := c.Reply(failureText); err != nil {
			c.Logger().WarnContext(c, "回复处理失败的提示失败", "error", err)
		}
	}
}
