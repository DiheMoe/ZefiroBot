package qq

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"regexp"
	"slices"
	"strings"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	renderrules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
	"github.com/DiheMoe/ZefiroBot/internal/lib/markdown"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// 回复里不写出用户输入的插件名。
// 机器人是群管理员时，原样拼接的用户输入可能触发 @ 全体成员。
const unknownPluginText = "插件不存在，发送“插件列表”查看可用插件"

func (r *registrar) registerManagement(members *member.Service) {
	isPlugin := plugin.RecognizableArgs(func(_ context.Context, call plugin.Call) (bool, error) {
		_, ok := r.access.Lookup(call.Args)
		return ok, nil
	})
	isBanTarget := plugin.RecognizableArgs(func(_ context.Context, call plugin.Call) (bool, error) {
		_, ok := banTargets(call.Workspace, call.Args, call.Mentioned)
		return ok, nil
	})
	r.handle([]string{command.ListPlugins}, plugin.NoArgs, r.listPlugins)
	r.handle([]string{command.Enable}, isPlugin, r.switchPlugin(true))
	r.handle([]string{command.Disable}, isPlugin, r.switchPlugin(false))
	r.handle([]string{command.Help}, isPlugin, r.help)
	superUserCommand(r, []string{command.EnableGlobally}, isPlugin, r.access.SuperUser, r.switchGlobal(false))
	superUserCommand(r, []string{command.DisableGlobally}, isPlugin, r.access.SuperUser, r.switchGlobal(true))
	superUserCommand(r, []string{command.Ban}, isBanTarget, members.SuperUser, ban(members, true))
	superUserCommand(r, []string{command.Unban}, isBanTarget, members.SuperUser, ban(members, false))
}

// 私聊里“封禁”后面写的不像 openid 时不认，否则“封禁 OK”这样的话会封掉一个不存在的人。
var openIDPattern = regexp.MustCompile(`^[0-9A-Fa-f]{32}$`)

func (r *registrar) listPlugins(c *zerino.Ctx, workspace plugin.Workspace, _ plugin.Actor) error {
	entries, err := r.access.List(c, workspace)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return c.Reply("暂无可用插件")
	}
	const (
		on = iota
		off
		blocked
	)
	states := [...]struct{ class, text string }{{"on", "已启用"}, {"off", "未启用"}, {"blocked", "已被全局关闭"}}
	var byState [len(states)][]string
	for _, e := range entries {
		state := off
		switch {
		case e.GloballyDisabled:
			state = blocked
		case e.Enabled:
			state = on
		}
		byState[state] = append(byState[state], e.Plugin.Name)
	}
	view := pluginListView{Workspace: workspaceLabel(workspace), On: len(byState[on]), Total: len(entries)}
	var text strings.Builder
	text.WriteString(workspaceLabel(workspace) + "的插件：")
	for state, names := range byState {
		for _, name := range names {
			view.Rows = append(view.Rows, pluginListRow{Class: states[state].class, Name: name})
			fmt.Fprintf(&text, "\n%s：%s", name, states[state].text)
		}
	}
	var page strings.Builder
	// 模板是固定的，执行出错只能是模板写错了。
	if err := pluginListPage.Execute(&page, view); err != nil {
		panic(err)
	}
	return r.send(c, workspace, plugin.Reply{Text: text.String(), HTML: page.String()})
}

type pluginListView struct {
	Workspace string
	On, Total int
	Rows      []pluginListRow
}

type pluginListRow struct{ Class, Name string }

var pluginListPage = template.Must(template.New("pluginList").Parse(`<style>
*{box-sizing:border-box;margin:0;padding:0}
.page{padding:24px;background:#fafafa;font-family:Inter,"Noto Sans CJK SC",sans-serif;color:#171717}
.panel{background:#fff;border:1px solid #eaeaea;border-radius:12px;overflow:hidden}
.head{display:flex;align-items:flex-end;justify-content:space-between;padding:22px 28px 20px;border-bottom:1px solid #eaeaea}
.title{font-size:26px;line-height:32px;font-weight:700;letter-spacing:-.02em;color:#000}
.sub{font-size:14px;line-height:20px;color:#666;margin-top:4px}
.count{font-family:"JetBrains Mono",monospace;font-size:14px;line-height:20px;color:#666;font-variant-numeric:tabular-nums}
.count b{font-size:26px;line-height:28px;font-weight:600;color:#000;letter-spacing:-.02em}
.rows{display:grid;grid-template-columns:1fr 1fr;column-gap:40px;padding:6px 28px 10px}
.row{display:flex;align-items:center;justify-content:space-between;padding:16px 0;border-bottom:1px solid #f0f0f0}
.row:nth-last-child(-n+2){border-bottom:none}
.name{font-size:17px;line-height:24px;font-weight:500;color:#000;letter-spacing:-.01em}
.off .name{color:#888}
.blocked .name{color:#bbb}
.sw{width:40px;height:24px;border-radius:12px;background:#eaeaea;position:relative}
.sw::after{content:"";position:absolute;top:3px;left:3px;width:18px;height:18px;border-radius:50%;background:#fff;box-shadow:0 1px 2px rgba(0,0,0,.15)}
.on .sw{background:#000}
.on .sw::after{left:19px}
.blocked .sw{background:#f5f5f5;box-shadow:inset 0 0 0 1px #eaeaea}
.blocked .sw::after{background:#e5e5e5;box-shadow:none}
</style>
<div class="page"><div class="panel">
<div class="head"><div><div class="title">插件列表</div><div class="sub">{{.Workspace}}</div></div><div class="count"><b>{{.On}}</b> / {{.Total}} 已启用</div></div>
<div class="rows">
{{range .Rows}}<div class="row {{.Class}}"><div class="name">{{.Name}}</div><div class="sw"></div></div>
{{end}}</div>
</div></div>
`))

func verb(enable bool) string {
	if enable {
		return "启用"
	}
	return "关闭"
}

func (r *registrar) switchPlugin(enable bool) callHandler {
	return func(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor) error {
		name := c.Route().Args
		if name == "" {
			return c.Reply("请填写插件名称，例如“" + verb(enable) + " 抽奖”")
		}
		d, err := r.access.Switch(c, workspace, actor, name, enable)
		if err != nil {
			return switchRefused(c, d, workspace, err)
		}
		return c.Reply(fmt.Sprintf("已在%s%s%s", workspaceLabel(workspace), verb(enable), d.Name))
	}
}

func (r *registrar) switchGlobal(disable bool) func(*zerino.Ctx, plugin.Workspace, *pluginaccess.SuperUser) error {
	return func(c *zerino.Ctx, workspace plugin.Workspace, su *pluginaccess.SuperUser) error {
		name := c.Route().Args
		if name == "" {
			return c.Reply("请填写插件名称，例如“全局" + verb(!disable) + " 抽奖”")
		}
		d, err := su.SetGloballyDisabled(c, name, disable)
		if err != nil {
			return switchRefused(c, d, workspace, err)
		}
		return c.Reply(fmt.Sprintf("已全局%s%s", verb(!disable), d.Name))
	}
}

// 群里的参数只能是 @，私聊里只能是一个 openid，否则超级用户对智能对话说的“封禁的规则是什么，@某人 你来说说”会把这个人封掉。
func banTargets(workspace plugin.Workspace, args string, mentioned []string) ([]string, bool) {
	if workspace.Kind != plugin.Group {
		return []string{args}, openIDPattern.MatchString(args)
	}
	targets := slices.Compact(slices.Sorted(slices.Values(mentioned)))
	for _, id := range targets {
		args = strings.ReplaceAll(args, plugin.Mention(id), "")
	}
	return targets, len(targets) > 0 && strings.TrimSpace(args) == ""
}

func ban(members *member.Service, ban bool) func(*zerino.Ctx, plugin.Workspace, *member.SuperUser) error {
	action, done := "解封", "已解封 %s"
	if ban {
		action, done = "封禁", "已封禁 %s，机器人不再响应该用户的消息，该用户也无法登录网页"
	}
	return func(c *zerino.Ctx, workspace plugin.Workspace, su *member.SuperUser) error {
		targets, ok := banTargets(workspace, c.Route().Args, mentioned(c))
		switch {
		case !ok:
			return c.Reply("用法：在群聊中发送“" + action + " @某人”，在私聊中发送“" + action + " <OpenID>”，不要附加其他内容")
		case len(targets) > 1:
			return c.Reply(fmt.Sprintf("一次只能%s一个用户，该消息 @ 了 %d 个用户", action, len(targets)))
		}
		target := targets[0]
		if err := su.Ban(c, target, ban); err != nil {
			return err
		}
		nickname, err := members.Nickname(c, target)
		if err != nil {
			c.Logger().WarnContext(c, "读取群昵称失败，回复里只写 openid", "error", err)
		}
		who := target
		if nickname != "" {
			who = message.EscapeTags(nickname) + "（" + target + "）"
		}
		return c.Reply(fmt.Sprintf(done, who))
	}
}

func (r *registrar) help(c *zerino.Ctx, workspace plugin.Workspace, _ plugin.Actor) error {
	if name := c.Route().Args; name != "" {
		d, ok := r.access.Lookup(name)
		if !ok {
			return c.Reply(unknownPluginText)
		}
		return r.sendHelp(c, workspace, d.Help)
	}
	entries, err := r.access.List(c, workspace)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString(helpCommands)
	b.WriteString("## " + workspaceLabel(workspace) + "启用的插件\n\n")
	enabled := 0
	for _, e := range entries {
		if !e.Enabled {
			continue
		}
		if enabled == 0 {
			b.WriteString("| 插件 | 说明 |\n| --- | --- |\n")
		}
		fmt.Fprintf(&b, "| %s（%s） | %s |\n", tableCell(e.Plugin.Name), e.Plugin.ID, tableCell(e.Plugin.Summary))
		enabled++
	}
	if enabled == 0 {
		b.WriteString(workspaceLabel(workspace) + "暂无已启用的插件。\n")
	}
	b.WriteString("\n智能对话和开发任务的命令见 `帮助智能对话`。")
	return r.sendHelp(c, workspace, b.String())
}

const helpCommands = "# 帮助\n\n" +
	"发送 `帮助<插件名>` 查看插件的用法，例如 `帮助抽奖`。带参数的命令大多可以省略空格，例如 `骰子2d6`。\n\n" +
	"## 常用命令\n\n" +
	"| 命令 | 说明 |\n" +
	"| --- | --- |\n" +
	"| `插件列表` | 查看可用插件及其启用状态 |\n" +
	"| `启用 <插件名>` | 在当前群聊或私聊中启用插件 |\n" +
	"| `关闭 <插件名>` | 在当前群聊或私聊中关闭插件 |\n" +
	"| `帮助<插件名>` | 查看本帮助，或指定插件的用法 |\n" +
	"| `whoami` | 查看自己的 OpenID |\n" +
	"| `重置密码` | 重新生成网页登录密码，仅限私聊 |\n" +
	"| `确认重置 <令牌>` | 确认在网页上申请的密码重置，机器人会回复一条带确认码的命令，原样发回后生效，仅限私聊 |\n" +
	"| `ping`、`version` | 检查机器人是否在线，查看版本号 |\n\n" +
	"启用和关闭插件的权限由各插件规定，一般为群主、管理员和超级用户。\n\n" +
	"超级用户可以在群聊中发送 `封禁 @某人`，或在私聊中发送 `封禁 <OpenID>`。封禁后机器人在所有群聊和私聊中不再响应该用户，该用户也无法登录网页。`解封` 的用法相同。\n\n"

// 插件的声明是可信的，所以不用 literal，只防着竖线把表格的一行拆开。
func tableCell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

// QQ 显示 Markdown 消息的效果很差，也显示不了表格，所以帮助先画成图发。
func (r *registrar) sendHelp(c *zerino.Ctx, workspace plugin.Workspace, help string) error {
	rest, sent := help, 0
	for rest != "" {
		page, next, _ := markdown.Cut(rest, qqmessage.BodyRunes)
		draw := func() ([]byte, error) { return r.pictures.Whole(c, renderrules.Document{Body: page}) }
		done, err := replyImage(c, r.pictures, workspace, draw, "帮助发不成图片，改发 Markdown")
		if err != nil {
			return err
		}
		if !done {
			break
		}
		rest = next
		sent++
	}
	parts, _ := qqmessage.SplitReply(rest, qqmessage.ReplyParts-sent)
	for _, part := range parts {
		if _, err := c.ReplyMessage(message.Markdown(part)); err != nil {
			return err
		}
	}
	return nil
}

func switchRefused(c *zerino.Ctx, d plugin.Descriptor, workspace plugin.Workspace, err error) error {
	switch {
	case errors.Is(err, accessrules.ErrNotUsableInGroups), errors.Is(err, accessrules.ErrNotUsableInPrivate):
		return c.Reply(d.Name + "不支持在" + kindLabel(workspace.Kind) + "中使用")
	case errors.Is(err, accessrules.ErrGloballyDisabled):
		return c.Reply(d.Name + "已被超级用户全局关闭，无法在此启用")
	}
	return err
}
