package qq

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/webhook"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/memory"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/plugincall"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// deploy/docker/compose.prod.yaml 和 deploy/helm/zefiro/templates/ingress.yaml 的路由规则写的是同一个路径，改的时候一起改。
const CallbackPath = "/callback"

// QQ 的命令菜单发出的命令带着 /。
func CommandPrefixes() []string { return []string{"/", ""} }

func PlatformCommands() []string {
	return []string{
		command.Ping, command.Version, command.Whoami,
		command.ResetPassword, command.ConfirmReset,
		command.ListPlugins, command.Enable, command.Disable, command.Help,
		command.EnableGlobally, command.DisableGlobally, command.Ban, command.Unban,
		command.ConfirmTask, command.CancelTask, command.TaskResult,
		command.NewConversation, command.Stop,
		command.Model, command.CompactionModel, command.FallbackModel, command.Price, command.Effort, command.Persona, command.Context,
		command.Memory, command.WorkspaceMemory, command.GlobalMemory, command.Usage, command.Budget,
	}
}

func NewCallbackHandler(bot *zerino.Bot, logger *slog.Logger) http.Handler {
	return webhook.NewHandler(bot, webhook.WithLogger(logger))
}

type Deps struct {
	Version   string
	Access    *pluginaccess.Service
	Agent     *agent.Service
	LLM       *llm.Service
	Memory    *memory.Service
	Tasks     *task.Service
	Pictures  *qqmessage.Pictures
	Accounts  *account.Service
	Members   *member.Service
	Plugins   *plugincall.Service
	PublicURL string
}

func Register(bot *zerino.Bot, d Deps) {
	bot.Use(replaceNULs, identify(d.Members))
	r := &registrar{bot: bot, access: d.Access, pictures: d.Pictures, flows: installDialogs(bot), names: map[string]bool{}}
	r.handle([]string{command.Ping}, plugin.NoArgs, func(c *zerino.Ctx, _ plugin.Workspace, _ plugin.Actor) error {
		return c.Reply("pong")
	})
	r.handle([]string{command.Version}, plugin.NoArgs, func(c *zerino.Ctx, _ plugin.Workspace, _ plugin.Actor) error {
		return c.Reply(d.Version)
	})
	r.handle([]string{command.Whoami}, plugin.NoArgs, func(c *zerino.Ctx, _ plugin.Workspace, actor plugin.Actor) error {
		return c.Reply(actor.ID)
	})
	r.registerAccount(d.Accounts, d.PublicURL)
	r.registerManagement(d.Members)
	plugins := d.Plugins.Plugins()
	for _, p := range plugins {
		r.registerPlugin(p)
	}
	r.registerTasks(d.Tasks)
	r.registerAgent(d.Agent, d.LLM, d.Memory, d.Members)
	r.checkPlatformCommands(plugins)
}

// PlatformCommands 少写一个名字时，技能和 MCP 服务可以用这个名字，用户和 Agent 就分不清说的是哪一个。
func (r *registrar) checkPlatformCommands(plugins []plugincall.Plugin) {
	listed := map[string]bool{}
	for _, name := range PlatformCommands() {
		listed[name] = true
	}
	for _, p := range plugins {
		for _, cmd := range p.Commands() {
			for _, name := range cmd.Names() {
				listed[name] = true
			}
		}
	}
	for name := range r.names {
		if !listed[name] {
			panic(fmt.Sprintf("平台的命令 %q 不在 PlatformCommands 里", name))
		}
		delete(listed, name)
	}
	for name := range listed {
		panic(fmt.Sprintf("PlatformCommands 里的 %q 没有注册", name))
	}
}

// replaceNULs 要在第一次调用 c.Text() 之前改事件，因为 Ctx 记住第一次算出的文字。
// NUL 换成 U+FFFD，因为 PostgreSQL 的 text 不接受 NUL，jsonb 不接受 \u0000，带着它们的消息存不进去。
func replaceNULs(next zerino.Handler) zerino.Handler {
	return func(c *zerino.Ctx) error {
		if m, ok := event.MessageOf(c.Event()); ok {
			m.Content = agentrules.ReplaceNUL(m.Content)
			m.Author.MemberNickname = agentrules.ReplaceNUL(m.Author.MemberNickname)
			for i := range m.Elements {
				m.Elements[i].Content = agentrules.ReplaceNUL(m.Elements[i].Content)
			}
		}
		return next(c)
	}
}

// 用户手打的 <@openid> 和真的 @ 写法一样，要去掉，否则 Agent 和插件分不清哪些人真的被 @ 了。
// 真的 @ 留着，模型设提醒时照抄它们。
func stripTags(c *zerino.Ctx, text string) string {
	real := map[string]bool{}
	for _, m := range c.MentionedMembers() {
		real[m.Tag()] = true
	}
	// 去掉一个标记以后，它两边的字可能又拼成一个标记，例如 <@all<@X>>，所以去到一个不剩为止。
	for {
		rest := withoutFaces(text)
		for _, tag := range event.MentionTags(text) {
			if !real[tag] {
				rest = strings.ReplaceAll(rest, tag, "")
			}
		}
		if rest == text {
			return strings.TrimSpace(text)
		}
		text = rest
	}
}

// 机器人发不出 QQ 的表情，插件把表情标记当成文字存下以后会原样发出去。
func withoutFaces(text string) string {
	return strings.TrimSpace(event.ReplaceFaces(text, func(event.Face) string { return "" }))
}
