package plugincall

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type Deps struct {
	Access      *pluginaccess.Service
	Attachments port.Attachments
	Plugins     []plugin.Plugin
	Logger      *slog.Logger
}

type Service struct {
	d Deps
}

func New(d Deps) *Service {
	for _, p := range d.Plugins {
		for _, cmd := range p.Commands {
			if (cmd.Run == nil) == (cmd.Dialog == nil) {
				panic(fmt.Sprintf("插件 %s 的命令 %q 要在 Run 和 Dialog 里设一个", p.Descriptor.ID, cmd.Names))
			}
		}
	}
	return &Service{d: d}
}

func (s *Service) Plugins() []Plugin {
	plugins := make([]Plugin, len(s.d.Plugins))
	for i, p := range s.d.Plugins {
		plugins[i] = Plugin{s: s, p: p}
	}
	return plugins
}

type Message struct {
	Workspace    plugin.Workspace
	Actor        plugin.Actor
	Args         string
	ReplyTo      string
	ReplyAt      time.Time
	Images       []string
	QuotedImages []string
	Mentioned    []string
}

func (s *Service) callOf(m Message) plugin.Call {
	return plugin.Call{Workspace: m.Workspace, Actor: m.Actor, Args: m.Args, ReplyTo: m.ReplyTo, ReplyAt: m.ReplyAt, Images: s.attachmentsOf(m.Images), QuotedImages: s.attachmentsOf(m.QuotedImages), Mentioned: m.Mentioned}
}

type PluginError struct {
	Plugin string
	Err    error
}

func (e *PluginError) Error() string { return fmt.Sprintf("插件 %s：%v", e.Plugin, e.Err) }

func (e *PluginError) Unwrap() error { return e.Err }

// Plugin、Command 和 Dialog 不交出插件自己的函数，入口只能用它们的方法运行插件，所以换一个入口也不会漏掉开关和权限的检查。
type Plugin struct {
	s *Service
	p plugin.Plugin
}

func (p Plugin) ID() string { return p.p.Descriptor.ID }

func (p Plugin) HasMatch() bool { return p.p.Match != nil }

func (p Plugin) TakesPresses() bool { return p.p.Press != nil }

func (p Plugin) Commands() []Command {
	commands := make([]Command, len(p.p.Commands))
	for i, cmd := range p.p.Commands {
		commands[i] = Command{p: p, cmd: cmd}
	}
	return commands
}

func (p Plugin) wrap(err error) error {
	if err == nil {
		return nil
	}
	return &PluginError{Plugin: p.ID(), Err: err}
}

func (p Plugin) usable(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor) (bool, error) {
	verdict, err := p.s.d.Access.Authorize(ctx, workspace, actor, p.p.Descriptor, plugin.Everyone)
	return err == nil && verdict == accessrules.Run, p.wrap(err)
}

func (p Plugin) Match(ctx context.Context, m Message) (plugin.Reply, bool, error) {
	if ok, err := p.usable(ctx, m.Workspace, m.Actor); err != nil || !ok {
		return plugin.Reply{}, false, err
	}
	reply, claimed, err := p.p.Match(ctx, p.s.callOf(m))
	return reply, claimed, p.wrap(err)
}

func (p Plugin) Press(ctx context.Context, press plugin.Press) (plugin.Reply, bool, error) {
	if ok, err := p.usable(ctx, press.Workspace, press.Actor); err != nil || !ok {
		return plugin.Reply{}, false, err
	}
	reply, err := p.p.Press(ctx, press)
	return reply, true, p.wrap(err)
}

type Command struct {
	p   Plugin
	cmd plugin.Command
}

func (c Command) Names() []string { return c.cmd.Names }

func (c Command) TakesArgs() bool { return c.cmd.Kind.TakesArgs() }

func (c Command) TakesGluedArgs() bool { return c.cmd.Kind.Recognizer() != nil }

func (c Command) Dialog() (Dialog, bool) { return Dialog{c: c}, c.cmd.Dialog != nil }

// claims 返回 false 时消息不归这条命令管，入口把它交给后面的路由。
// 插件在这里关着时也是这样，否则 Agent 和群聊记录收不到这条消息。
// glued 表示参数直接接在命令名后面，这样的消息可能是在聊天，所以发消息的人不能在这里用这条命令，或者查不出能不能用时，也交给后面的路由。
// 隔着空白写的才返回错误说明原因。
func (c Command) claims(ctx context.Context, m Message, glued bool) (bool, error) {
	ok, err := c.p.s.d.Access.AuthorizeCommand(ctx, m.Workspace, m.Actor, c.p.p.Descriptor, c.cmd)
	switch {
	case glued && accessrules.Refused(err):
		return false, nil
	case glued && err != nil:
		c.p.s.d.Logger.WarnContext(ctx, "查不出插件能不能在这里用，直接接着参数的命令当作聊天处理", "plugin", c.p.ID(), "error", err)
		return false, nil
	case err != nil || !ok || !glued:
		return ok, c.p.wrap(err)
	}
	ok, err = c.cmd.Kind.Recognizer()(ctx, c.p.s.callOf(m))
	return ok, c.p.wrap(err)
}

// 命令自己返回的 *plugin.Denied 照常算运行过，因为命令可能已经改了数据或者发过消息。
func (c Command) Run(ctx context.Context, m Message, glued bool) (plugin.Reply, bool, error) {
	if ok, err := c.claims(ctx, m, glued); err != nil || !ok {
		return plugin.Reply{}, false, err
	}
	reply, err := c.cmd.Run(ctx, c.p.s.callOf(m))
	return reply, true, c.p.wrap(err)
}

type Dialog struct {
	c Command
}

// Name 在所有插件里不重复，插件改了对话的版本以后也跟着变。
func (d Dialog) Name() string { return d.c.p.ID() + "." + d.c.cmd.Dialog.Name() }

func (d Dialog) StepCount() int { return d.c.cmd.Dialog.StepCount() }

// 入口在命令所在的消息上调用 Claims，返回 false 时不开始对话。
func (d Dialog) Claims(ctx context.Context, m Message, glued bool) (bool, error) {
	return d.c.claims(ctx, m, glued)
}

// Step 每次都检查开关和权限，因为两步之间插件可能被关掉，这个人也可能不再是管理员。
func (d Dialog) Step(ctx context.Context, i int, m Message, state []byte) (plugin.Reply, plugin.Action, []byte, error) {
	if ok, err := d.c.claims(ctx, m, false); err != nil || !ok {
		return plugin.Reply{}, plugin.End, nil, err
	}
	reply, action, next, err := d.c.cmd.Dialog.Step(ctx, i, d.c.p.s.callOf(m), state)
	return reply, action, next, d.c.p.wrap(err)
}
