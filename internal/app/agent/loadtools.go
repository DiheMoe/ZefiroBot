package agent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var builtinGroupNames = map[string]string{
	rules.BuiltinGroup(rules.StartTaskTool):      "开发任务",
	rules.BuiltinGroup(rules.PushBranchTool):     "推送任务的提交，看和改 PR、issue、评论、合并、CI",
	rules.BuiltinGroup(rules.UploadFileTool):     "上传文件，给用户下载链接",
	rules.BuiltinGroup(rules.DeployWebsiteTool):  "做网页和网页小游戏，下线发布过的网页",
	rules.BuiltinGroup(rules.RenderMarkdownTool): "把 Markdown、HTML 或者代码做成图片，例如海报、卡片、小票和代码截图",
	rules.BuiltinGroup(rules.SendMessageTool):    "主动发消息、发私聊、发到别的群，查群主、管理员和群成员，看群友和你自己的头像",
}

type toolGroup struct {
	id    string
	name  string
	tools []string
}

func toolGroups(tools []workspaceTool) []toolGroup {
	var groups []toolGroup
	for _, t := range tools {
		if t.group == "" {
			continue
		}
		i := slices.IndexFunc(groups, func(g toolGroup) bool { return g.id == t.group })
		if i < 0 {
			name := builtinGroupNames[t.group]
			if t.owner != nil {
				name = t.owner.Name
			}
			i, groups = len(groups), append(groups, toolGroup{id: t.group, name: name})
		}
		groups[i].tools = append(groups[i].tools, t.Name)
	}
	return groups
}

// 工具的声明每次请求都要带上，所以不常用的工具平时只在这里列出名字，用到时才加载声明。
func loadToolsTool(groups []toolGroup) plugin.Tool {
	var b strings.Builder
	b.WriteString("加载一组不常用的内置工具，加载以后直接调用，不用重复加载。用户要做的事属于下面某一组时先加载，不要说做不到。\n")
	ids := make([]string, len(groups))
	for i, g := range groups {
		ids[i] = g.id
		fmt.Fprintf(&b, "\n- %s（%s）：%s", g.id, g.name, strings.Join(g.tools, "、"))
	}
	return plugin.Tool{
		Name:        rules.LoadToolsTool,
		Description: b.String(),
		Params:      []plugin.Param{{Name: "group", Description: "要加载哪一组。", Type: plugin.ParamString, Enum: ids, Required: true}},
		Permission:  plugin.Everyone,
	}
}

func (l *loop) loadGroup(args json.RawMessage, result *rules.ToolResult) {
	var a struct {
		Group string `json:"group"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		result.Text = "参数不对。"
		return
	}
	for _, t := range l.tools {
		if t.group == a.Group {
			result.Loads = append(result.Loads, t.Name)
		}
	}
	result.Text, result.Error = "加载好了，可以调用 "+strings.Join(result.Loads, "、")+"。", false
}
