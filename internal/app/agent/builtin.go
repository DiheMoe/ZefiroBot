package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"time"

	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// l 为 nil 时只能读工具的声明，不能调用 Run，New 检查声明时就是这样，这时没有填 key 的工具也在里面。
func (s *Service) builtinTools(l *loop) []plugin.Tool {
	tools := []plugin.Tool{clockTool(), s.pluginHelpTool(), l.chatSearchTool(), l.updateMemoryTool(), s.readSkillTool()}
	tools = append(tools, l.mcpTools()...)
	if l.hasKey(rules.WebSearchTool) {
		tools = append(tools, l.webSearchTool())
	}
	tools = append(tools, l.webFetchTool())
	if s.d.ImageStore != nil && (l == nil || len(l.drawingModels) > 0) {
		tools = append(tools, l.generateImageTool())
	}
	if s.d.ImageStore != nil && s.d.Pictures != nil {
		tools = append(tools, l.renderTools()...)
	}
	tools = append(tools, l.sendMessageTool(s.d.ImageStore != nil))
	tools = append(tools, s.listMembersTool())
	if s.d.ImageStore != nil {
		tools = append(tools, l.getAvatarTool())
	}
	if s.d.PublicFiles != nil {
		tools = append(tools, l.uploadFileTool())
	}
	if l.hasKey(rules.DeployWebsiteTool) {
		tools = append(tools, l.deployWebsiteTool(), l.deleteWebsiteTool())
	}
	if s.d.Tasks != nil {
		tools = append(tools, l.taskTools()...)
		if l.hasKey(rules.CodeHostWriteTool) {
			tools = append(tools, l.pushBranchTool())
		}
	}
	if l.hasKey(rules.CodeHostWriteTool) {
		tools = append(tools, l.codeHostTools()...)
	}
	return tools
}

func (l *loop) hasKey(tool string) bool {
	return l == nil || l.toolKeys[tool].APIKey != ""
}

const defaultTimezone = "Asia/Shanghai"

func clockTool() plugin.Tool {
	return plugin.Tool{
		Name:        rules.ClockTool,
		Description: "查现在的时间。北京时间看最新一条记录的头部，要别的时区或者精确到秒时才调用。",
		Params: []plugin.Param{{
			Name:        "timezone",
			Description: "IANA 时区名，例如 Asia/Tokyo，默认 " + defaultTimezone + "。",
			Type:        plugin.ParamString,
		}},
		Returns:    `{"time": RFC 3339 格式的时间, "timezone", "weekday": 例如“周三”}`,
		Permission: plugin.Everyone,
		Run:        clock,
	}
}

func clock(_ context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Timezone string `json:"timezone"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 clock 的参数：%w", err)
	}
	name := cmp.Or(args.Timezone, defaultTimezone)
	loc, err := time.LoadLocation(name)
	if err != nil {
		return plugin.ToolReply{Text: "不认识这个时区。请用 IANA 时区名，例如 " + defaultTimezone + "。", Error: true}, nil
	}
	now := time.Now().In(loc)
	text := fmt.Sprintf("%s %s %s（%s，UTC%s）",
		now.Format(time.DateOnly), rules.WeekdayName(now.Weekday()), now.Format(time.TimeOnly), name, now.Format("-07:00"))
	data, err := json.Marshal(struct {
		Time     string `json:"time"`
		Timezone string `json:"timezone"`
		Weekday  string `json:"weekday"`
	}{now.Format(time.RFC3339), name, rules.WeekdayName(now.Weekday())})
	return plugin.ToolReply{Text: text, Data: data}, err
}
