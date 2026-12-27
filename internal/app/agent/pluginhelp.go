package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const unknownPluginText = "没有这个插件。不写 plugin 可以列出这里能用的插件。"

func (s *Service) pluginHelpTool() plugin.Tool {
	return plugin.Tool{
		Name: rules.PluginHelpTool,
		Description: "查机器人的插件和命令。用户问机器人能做什么、功能或命令怎么用时调用，不要凭印象回答。" +
			"不写 plugin 时列出这里能用的插件。插件以外的平台命令，让用户发“" + command.Help + "”查看。",
		Params: []plugin.Param{{
			Name:        "plugin",
			Description: "插件名或标识，例如“提醒”或 reminder。",
			Type:        plugin.ParamString,
		}},
		Permission: plugin.Everyone,
		Run:        s.pluginHelp,
	}
}

func (s *Service) pluginHelp(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Plugin string `json:"plugin"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 plugin_help 的参数：%w", err)
	}
	entries, err := s.d.Access.List(ctx, call.Workspace)
	if err != nil {
		return plugin.ToolReply{}, fmt.Errorf("读取这个工作区的插件：%w", err)
	}
	if strings.TrimSpace(args.Plugin) == "" {
		return plugin.ToolReply{Text: pluginList(entries)}, nil
	}
	d, ok := s.d.Access.Lookup(args.Plugin)
	if !ok {
		return toolError(unknownPluginText), nil
	}
	i := slices.IndexFunc(entries, func(e pluginaccess.Entry) bool { return e.Plugin.ID == d.ID })
	switch {
	case i < 0:
		return plugin.ToolReply{Text: "这个插件不能用在" + kindName(call.Workspace.Kind) + "里。\n\n" + d.Help}, nil
	case entries[i].GloballyDisabled:
		return plugin.ToolReply{Text: "这个插件被超级用户全局关闭了，这里现在用不了。\n\n" + d.Help}, nil
	case !entries[i].Enabled:
		note := fmt.Sprintf("这个插件在这里还没有启用，%s发“%s %s”就能启用。\n\n", switchers(d.SwitchPermission, call.Workspace.Kind), command.Enable, d.Name)
		return plugin.ToolReply{Text: note + d.Help}, nil
	}
	return plugin.ToolReply{Text: d.Help}, nil
}

func pluginList(entries []pluginaccess.Entry) string {
	if len(entries) == 0 {
		return "这里没有能用的插件。"
	}
	var b strings.Builder
	b.WriteString("这里能用的插件：\n")
	for _, e := range entries {
		state := "已启用"
		switch {
		case e.GloballyDisabled:
			state = "被超级用户全局关闭"
		case !e.Enabled:
			state = "没有启用"
		}
		fmt.Fprintf(&b, "- %s（%s，%s）：%s\n", e.Plugin.Name, e.Plugin.ID, state, e.Plugin.Summary)
	}
	return b.String()
}

func kindName(kind plugin.WorkspaceKind) string {
	if kind == plugin.Group {
		return "群"
	}
	return "私聊"
}

// 私聊里工作区管理员就是这个私聊的用户，所以开关权限是工作区管理员的插件，用户自己就能启用。
func switchers(perm plugin.Permission, kind plugin.WorkspaceKind) string {
	switch {
	case perm == plugin.SuperUserOnly:
		return "超级用户"
	case kind == plugin.Private:
		return "用户自己"
	}
	return "群主、管理员和超级用户"
}
