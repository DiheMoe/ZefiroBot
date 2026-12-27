package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/lib/canonjson"
	"github.com/DiheMoe/ZefiroBot/internal/lib/hiddenchar"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// MCP 工具在别的服务上执行，可能很慢，所以等得比默认的 toolTimeout 久。
	mcpToolTimeout = 120 * time.Second
	searchShown    = 5
	restShown      = 20
	// 工具结果在 rules.ToolResultLimit 处截断，留出开头的说明和最后列出的其余工具名的位置。
	searchResultRunes = rules.ToolResultLimit - 500
	descriptionLimit  = 2000
	mcpErrorLimit     = 500
)

const (
	noMCPToolsText      = "这里没有可用的外部工具。"
	nativeToolText      = "这是内置的工具，请直接调用它，不要通过 call_tool。"
	unknownMCPToolText  = "没有这个外部工具，或者它现在不能用。先用 tool_search 搜索，name 要写搜索结果里的完整名字。"
	notReadOnlyText     = "脚本里只能调用 MCP 服务器声明为只读的工具，这个工具没有声明，没有执行。需要的话在脚本外面用 call_tool 调用。"
	definitionText      = "MCP 服务器说这个工具的定义和机器人记下的不一样，这次调用没有执行。机器人正在重新读取它的定义，稍后用 tool_search 按完整名字再搜一次，按新的参数调用。"
	mcpUnreachableText  = "无法连接这个工具的 MCP 服务器，这次调用没有执行。"
	inputRequiredText   = "这个工具需要额外的输入，现在不支持。"
	resultUnknownText   = "拿不到这次调用的结果，工具可能已经执行了。有副作用的调用，重新调用之前先确认它有没有生效。"
	searchNotFoundText  = "没有找到相关的工具。换个说法再搜，或者不写 query 列出这里能用的服务器。"
	searchFoundHeadText = "用 call_tool 调用，name 写工具的完整名字，arguments 按参数的 JSON Schema 写一个 JSON 对象的文本。"
)

// tool_search 和 call_tool 的声明是固定的，不随 MCP 服务和工具的增删变化，所以工具列表一直不变，提示缓存和思考内容不受影响。
func (l *loop) mcpTools() []plugin.Tool {
	return []plugin.Tool{
		{
			Name:        rules.ToolSearchTool,
			Description: "搜索 MCP 服务器提供的外部工具。内置的工具做不到的事，先按要做的事搜索，再用 call_tool 调用。不写 query 时列出这里能用的服务器。",
			Params: []plugin.Param{{
				Name:        "query",
				Description: "要做的事或者工具名，例如“查天气”或者 github.create_issue。",
				Type:        plugin.ParamString,
			}},
			Permission: plugin.Everyone,
			Run:        l.toolSearch,
		},
		{
			Name:        rules.CallToolTool,
			Description: "调用 tool_search 搜到的外部工具。",
			Params: []plugin.Param{
				{
					Name:        "name",
					Description: "搜到的完整名字。",
					Type:        plugin.ParamString,
					Required:    true,
				},
				{
					Name:        "arguments",
					Description: `JSON 对象的文本，按搜到的 JSON Schema 写，例如 {"city":"北京"}，没有参数时写 {}。`,
					Type:        plugin.ParamString,
					Required:    true,
				},
			},
			Returns:    "外部工具给的结构化结果，结构由那个工具决定。没给时是一个字符串，内容是工具返回的文字。",
			Permission: plugin.Everyone,
			Run: func(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
				return l.callTool(ctx, call, false)
			},
		},
	}
}

func (l *loop) toolSearch(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 tool_search 的参数：%w", err)
	}
	servers, err := l.mcpServers(ctx, call)
	if err != nil {
		return plugin.ToolReply{}, err
	}
	if len(servers) == 0 {
		return plugin.ToolReply{Text: noMCPToolsText}, nil
	}
	if strings.TrimSpace(args.Query) == "" {
		return plugin.ToolReply{Text: serverList(servers)}, nil
	}
	var candidates []mcp.Candidate
	for _, srv := range servers {
		tools, err := l.s.d.MCP.Definitions(ctx, srv)
		if err != nil {
			return plugin.ToolReply{}, err
		}
		for _, t := range tools {
			candidates = append(candidates, mcp.Candidate{Server: srv.Name, ServerDescription: srv.Description, Tool: t})
		}
	}
	found := mcp.Search(args.Query, candidates)
	if len(found) == 0 {
		return plugin.ToolReply{Text: searchNotFoundText}, nil
	}
	return plugin.ToolReply{Text: searchResult(found)}, nil
}

func serverList(servers []mcp.Server) string {
	var b strings.Builder
	b.WriteString("这里能用的 MCP 服务器，写 query 搜索它们的工具：\n")
	for _, srv := range servers {
		fmt.Fprintf(&b, "- %s（%d 个工具）：%s\n", srv.Name, len(srv.Tools), srv.Description)
	}
	return b.String()
}

// 工具的名字、说明和 schema 是 MCP 服务写的，没有人看过，所以去掉不可见的字符，免得里面藏着指令。
func searchResult(found []mcp.Candidate) string {
	var b strings.Builder
	var rest []string
	shown := 0
	for _, c := range found {
		block, ok := "", false
		if shown < searchShown {
			block, ok = fittingBlock(c, searchResultRunes-utf8.RuneCountInString(b.String()), shown == 0)
		}
		if !ok {
			rest = append(rest, c.FullName())
			continue
		}
		b.WriteString(block)
		shown++
	}
	head := fmt.Sprintf("找到 %d 个工具。%s\n", shown, searchFoundHeadText)
	if len(rest) > 0 {
		fmt.Fprintf(&b, "\n还有 %d 个工具也可能有关，用完整名字搜索可以看到它们的参数：%s\n", len(rest), strings.Join(rest[:min(len(rest), restShown)], "、"))
	}
	return hiddenchar.Strip(head + b.String())
}

// 第一个工具总要给出来，最后一种写法也放不下时照样给，由工具结果的上限截断。
func fittingBlock(c mcp.Candidate, room int, first bool) (string, bool) {
	var head strings.Builder
	fmt.Fprintf(&head, "\n## %s\n服务器：%s（%s）\n", c.FullName(), c.Server, c.ServerDescription)
	if c.Tool.Title != "" {
		fmt.Fprintf(&head, "标题：%s\n", c.Tool.Title)
	}
	fmt.Fprintf(&head, "说明：%s\n", truncate.RunesEllipsis(c.Tool.Description, descriptionLimit))
	forms := schemaForms(c.Tool.InputSchema, first)
	for i, form := range forms {
		block := head.String() + form
		if utf8.RuneCountInString(block) <= room || first && i == len(forms)-1 {
			return block, true
		}
	}
	return "", false
}

// 第一个工具用的是整个结果的位置，放不下就是完整的 schema 太长。
// 后面的工具放不下，多半只是这次结果里剩下的位置不够，所以让模型按完整名字单独搜它。
func schemaForms(schema json.RawMessage, first bool) []string {
	if len(schema) == 0 {
		return []string{"参数的 JSON Schema：{}\n"}
	}
	why, hint := "完整的 schema 太长", ""
	if !first {
		why, hint = "这次结果里剩下的位置放不下完整的 schema", "按完整名字单独搜这个工具可以看到完整的 schema。\n"
	}
	forms := []string{"参数的 JSON Schema：" + string(schema) + "\n"}
	if compact, err := mcp.CompactSchema(schema); err == nil {
		forms = append(forms, "参数的 JSON Schema（"+why+"，这里去掉了各级的 description、title 和 examples）："+string(compact)+"\n"+hint)
	}
	if params, err := mcp.Params(schema); err == nil {
		var b strings.Builder
		b.WriteString(why + "，这里只列出参数名、类型和是否必填：\n")
		for _, p := range params {
			kind, need := cmp.Or(p.Type, "没有写类型"), "可选"
			if p.Required {
				need = "必填"
			}
			fmt.Fprintf(&b, "- %s（%s，%s）\n", p.Name, kind, need)
		}
		forms = append(forms, b.String()+hint)
	}
	return forms
}

func (l *loop) callTool(ctx context.Context, call plugin.ToolCall, readOnly bool) (plugin.ToolReply, error) {
	name, args, err := rules.ParseCallTool(call.Args)
	if err != nil {
		return toolError("参数不对：" + err.Error() + "。"), nil
	}
	srv, tool, refusal, err := l.mcpTool(ctx, name, call)
	if err != nil {
		return plugin.ToolReply{}, err
	}
	if refusal != "" {
		return toolError(refusal), nil
	}
	if readOnly && !tool.ReadOnly {
		return toolError(notReadOnlyText), nil
	}
	result, err := l.s.d.MCP.Call(ctx, srv, tool, args)
	if err != nil {
		if ctx.Err() == nil {
			l.s.d.Logger.WarnContext(ctx, "调用 MCP 工具失败", "workspace_kind", string(l.workspace.Kind), "workspace_id", l.workspace.ID,
				"server", srv, "tool", tool.Name, "error", err)
		}
		return toolError(mcpErrorText(err)), nil
	}
	text := mcpResultText(result)
	if result.IsError {
		return toolError(text), nil
	}
	data, err := mcpResultData(result.Structured, text)
	return plugin.ToolReply{Text: text, Data: data}, err
}

func (t *turn) mcpServers(ctx context.Context, call plugin.ToolCall) ([]mcp.Server, error) {
	servers, err := t.s.d.MCP.Usable(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取 MCP 服务：%w", err)
	}
	return slices.DeleteFunc(servers, func(srv mcp.Server) bool {
		return t.authorizeServer(srv, call) != ""
	}), nil
}

func (t *turn) authorizeServer(srv mcp.Server, call plugin.ToolCall) string {
	perm := srv.Permission()
	switch {
	case !perm.Allows(t.workspace.Kind, call.Actor):
		return deniedToolText
	case call.Authority < perm:
		return noSuperUserAuthorityText
	}
	return ""
}

// 搜到以后服务可能被关掉、工具可能被移除，所以调用之前再查一次。
func (l *loop) mcpTool(ctx context.Context, name string, call plugin.ToolCall) (mcp.Server, mcp.Definition, string, error) {
	serverName, toolName, ok := mcp.SplitFullName(name)
	if !ok {
		if _, found := l.tool(name); found {
			return mcp.Server{}, mcp.Definition{}, nativeToolText, nil
		}
		return mcp.Server{}, mcp.Definition{}, unknownMCPToolText, nil
	}
	servers, err := l.s.d.MCP.Usable(ctx)
	if err != nil {
		return mcp.Server{}, mcp.Definition{}, "", fmt.Errorf("读取 MCP 服务：%w", err)
	}
	i := slices.IndexFunc(servers, func(srv mcp.Server) bool { return srv.Name == serverName })
	if i < 0 {
		return mcp.Server{}, mcp.Definition{}, unknownMCPToolText, nil
	}
	srv := servers[i]
	if refusal := l.authorizeServer(srv, call); refusal != "" {
		return srv, mcp.Definition{}, refusal, nil
	}
	tools, err := l.s.d.MCP.Definitions(ctx, srv)
	if err != nil {
		return srv, mcp.Definition{}, "", err
	}
	j := slices.IndexFunc(tools, func(t mcp.Definition) bool { return t.Name == toolName })
	if j < 0 {
		return srv, mcp.Definition{}, unknownMCPToolText, nil
	}
	return srv, tools[j], "", nil
}

// 每种错误都要说清楚工具有没有执行，模型据此决定要不要重新调用。
func mcpErrorText(err error) string {
	var refused *port.MCPRefusedError
	var reported *port.MCPServerError
	switch {
	case errors.Is(err, port.ErrMCPDefinitionChanged):
		return definitionText
	case errors.Is(err, port.ErrMCPUnreachable):
		return mcpUnreachableText
	case errors.As(err, &refused):
		return hiddenchar.Strip("MCP 服务器拒绝了这次调用，工具没有执行。" + truncate.RunesEllipsis(refused.Reason, mcpErrorLimit))
	case errors.Is(err, port.ErrMCPInputRequired):
		return inputRequiredText
	case errors.As(err, &reported):
		return hiddenchar.Strip(fmt.Sprintf("MCP 服务器返回了错误：%s\n这个错误不能说明工具有没有执行，有副作用的调用，重新调用之前先确认它有没有生效。", truncate.RunesEllipsis(reported.Message, mcpErrorLimit)))
	}
	return resultUnknownText
}

// 图片和音频先不交给模型，因为工具结果里的图片三家协议的支持不一样。
// 资源链接只写出来，不自动去读，因为里面的地址是服务写的。
func mcpResultText(result port.MCPToolResult) string {
	var parts []string
	for _, c := range result.Content {
		if forUserOnly(c) {
			parts = append(parts, "[一段只给用户看的内容，没有交给你]")
			continue
		}
		switch c.Kind {
		case port.MCPText:
			parts = append(parts, c.Text)
		case port.MCPImage:
			parts = append(parts, fmt.Sprintf("[一张图片（%s），没有交给你]", c.MIMEType))
		case port.MCPAudio:
			parts = append(parts, fmt.Sprintf("[一段音频（%s），没有交给你]", c.MIMEType))
		case port.MCPResourceLink:
			parts = append(parts, collapseSpaces(fmt.Sprintf("[资源链接] %s %s %s", c.Name, c.URI, c.Description)))
		case port.MCPEmbeddedResource:
			if c.Data != nil {
				parts = append(parts, fmt.Sprintf("[一个二进制资源 %s（%s，%d 字节），没有交给你]", c.URI, c.MIMEType, len(c.Data)))
				continue
			}
			parts = append(parts, "[资源 "+c.URI+"]\n"+c.Text)
		default:
			parts = append(parts, fmt.Sprintf("[一个读不了的 %s 内容块，没有交给你]", c.Type))
		}
	}
	if structured := result.Structured; structured != nil && !repeated(structured, result.Content) {
		var compact bytes.Buffer
		if json.Compact(&compact, structured) != nil {
			compact.Write(structured)
		}
		parts = append(parts, "[结构化结果]\n"+compact.String())
	}
	text := strings.TrimSpace(hiddenchar.Strip(strings.Join(parts, "\n\n")))
	if text == "" {
		return emptyResultText
	}
	return text
}

// structured 不一定是合法的 JSON，因为适配器在 JSON 原文上换掉凭证，换掉的是一个数字时就不合法了。
// 先换成规范的写法再去掉不可见的字符，否则写成 \u200b 这种转义的会留下，脚本解析以后又变回不可见的字符。
func mcpResultData(structured json.RawMessage, text string) (json.RawMessage, error) {
	canonical, err := canonjson.Canonical(structured)
	if err != nil {
		return json.Marshal(text)
	}
	return json.RawMessage(hiddenchar.Strip(string(canonical))), nil
}

func forUserOnly(c port.MCPContent) bool {
	return slices.Equal(c.Audience, []string{"user"})
}

// MCP 规范建议返回结构化结果的工具同时在一段文字里放序列化以后的 JSON，这时只留一份。
// 只给用户看的文字块不交给模型，和它相同的结构化结果要留下。
func repeated(structured json.RawMessage, content []port.MCPContent) bool {
	want, err := canonjson.Canonical(structured)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(content, func(c port.MCPContent) bool {
		got, err := canonjson.Canonical([]byte(c.Text))
		return c.Kind == port.MCPText && !forUserOnly(c) && err == nil && string(got) == string(want)
	})
}
