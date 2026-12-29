package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	maxToolRounds = 8
	callsPerRound = 8
	sameCallLimit = 2
	toolTimeout   = 30 * time.Second
)

const (
	truncatedCallText   = "回复因为太长被截断了，这个调用没有执行，参数可能不完整。需要的话请重新调用。"
	lostResultText      = "程序中途重启了，不知道这个调用有没有执行完。有副作用的调用可能已经执行过，重新调用之前先确认它有没有生效。只读的调用可以直接重新调用。"
	stoppedCallText     = "用户停止了这一轮，不知道这个调用有没有执行完。有副作用的调用可能已经生效，重新调用之前先确认。"
	toolsClosedCallText = "这一轮不能再调用工具，这个调用没有执行。请直接给出最终回答。"
	unknownToolText     = "没有这个工具。"
	deniedToolText      = "发起这一轮对话的人没有权限使用这个工具。"
	unavailableToolText = "这个工具现在不能用。"
	emptyResultText     = "（工具没有返回内容）"
	contextFullText     = "上下文快满了，这一轮接下来不能再调用工具，请用已有的结果直接给出最终回答。"
)

var (
	extraCallText    = fmt.Sprintf("一次最多调用 %d 个工具，这个调用没有执行。", callsPerRound)
	repeatedCallText = fmt.Sprintf("同样的调用已经执行过 %d 次，没有再执行。请直接使用之前的结果。", sameCallLimit)
)

const timedOutCallText = "工具 %s 在 %d 秒内没有完成，结果未知。它可能还在执行，有副作用的调用可能已经生效，重新调用之前先确认它有没有生效。"

type workspaceTool struct {
	plugin.Tool
	owner *plugin.Descriptor
	group string
}

// 工具列表不随发言人变化，只有超级用户能用的工具也列给所有人，否则同一个工作区的请求开头会变来变去，缓存一直命不中。
func (l *loop) buildToolList(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	entries, err := l.s.d.Access.List(ctx, l.workspace)
	if err != nil {
		return fmt.Errorf("%w：读取这个工作区开着的插件：%w", errStore, err)
	}
	enabled := make(map[string]bool, len(entries))
	for _, e := range entries {
		enabled[e.Plugin.ID] = e.Enabled
	}
	keys, err := l.s.d.ToolKeys.ToolKeys(ctx)
	if err != nil {
		return fmt.Errorf("%w：%w", errStore, err)
	}
	l.toolKeys = make(map[string]port.ToolKey, len(keys))
	for _, k := range keys {
		if k.APIKey != "" && l.s.runsOn(k.Tool, k.Service) {
			l.toolKeys[k.Tool] = k
		}
	}
	l.drawingModels, err = l.s.d.LLM.DrawingModels(ctx, l.settings)
	if err != nil {
		return fmt.Errorf("%w：%w", errStore, err)
	}
	var tools []workspaceTool
	for _, t := range l.s.builtinTools(l) {
		tools = append(tools, workspaceTool{Tool: t, group: rules.BuiltinGroup(t.Name)})
	}
	for _, p := range l.s.d.Plugins {
		if !enabled[p.Descriptor.ID] {
			continue
		}
		for _, t := range p.Tools {
			tools = append(tools, workspaceTool{Tool: t, owner: &p.Descriptor, group: p.Descriptor.ID})
		}
	}
	byName := func(a, b workspaceTool) int { return strings.Compare(a.Name, b.Name) }
	slices.SortFunc(tools, byName)
	groups := toolGroups(tools)
	if l.s.d.Scripts != nil {
		tools = append(tools, workspaceTool{Tool: runCodeTool(tools)})
	}
	tools = append(tools, workspaceTool{Tool: loadToolsTool(groups)})
	slices.SortFunc(tools, byName)
	l.tools = tools
	l.declare()
	l.callCounts = map[string]int{}
	return nil
}

// 换了模型要重新声明，因为两个服务商不一定都能等用到时才加载工具。
func (l *loop) declare() {
	defers := l.model.DefersTools()
	l.decls = nil
	for _, t := range l.tools {
		if t.Name == rules.LoadToolsTool && !defers {
			continue
		}
		l.decls = append(l.decls, rules.ToolDecl{Name: t.Name, Description: t.Description, Params: t.Params, Deferred: defers && t.group != ""})
	}
	l.fingerprint = rules.Fingerprint(l.s.prompt, l.decls, l.model.ImageInput, l.model.WireVersion(), l.model.Provider.ID, l.model.Model)
}

func (s *Service) actor(m rules.Message) plugin.Actor {
	return plugin.Actor{ID: m.SpeakerID, Role: m.Role, SuperUser: s.isSuperUser(m.SpeakerID)}
}

// 没有结果的调用不重新执行，因为有的工具有副作用，而它们可能已经执行过。
func (sg *segment) fillPending(ctx context.Context, text string, restored bool) error {
	uses := rules.PendingToolUses(sg.entries)
	if len(uses) == 0 {
		return nil
	}
	results := make([]rules.ToolResult, len(uses))
	for i, u := range uses {
		results[i] = rules.ToolResult{UseID: u.ID, Name: u.Name, Text: text, Error: true, Restored: restored}
	}
	return sg.append(ctx, rules.Entry{Results: results})
}

// 接着回答的一轮不能从零算，否则读过网页以后重启一次就能调用只给超级用户用的工具。
// 现在不在工具列表里的工具也算进 untrustedRead，它可能属于后来关掉的插件，结果里可能有别人写的内容。
func (l *loop) countEarlierCalls() {
	// Google 给调用的编号每批都从 0 开始，所以按调用的编号查的 sending 每条回复都重新记。
	var sending map[string]json.RawMessage
	for _, e := range l.entries {
		if e.Seq <= l.turnSeq {
			continue
		}
		if n := len(e.Results); n > 0 && e.Results[n-1].ClosesTools {
			l.toolsClosed = true
		}
		for _, r := range e.Results {
			if r.Script != nil {
				l.scriptCalls.Add(int64(len(r.Script.Calls)))
			}
			if args, ok := sending[r.UseID]; ok {
				l.restoreSend(args, r)
			}
		}
		if e.Reply == nil {
			continue
		}
		sending = map[string]json.RawMessage{}
		for _, u := range e.Reply.Uses {
			l.untrustedRead |= rules.ReadsUntrusted(u.Name)
			tool, ok := l.tool(u.Name)
			if !ok {
				continue
			}
			args, key, err := parseCall(tool, u)
			if err != nil {
				continue
			}
			l.callCounts[key]++
			if u.Name == rules.SendMessageTool {
				sending[u.ID] = args
			}
		}
	}
}

func callKey(name string, args json.RawMessage) string {
	return name + "\x00" + string(args)
}

// 通过 call_tool 调用的 MCP 工具按它自己的名字和参数算是不是同样的调用，不然换一种写法就能把同一个调用再执行两次。
// 键带着 call_tool 的前缀，模型错把内置工具的名字写进 call_tool 时，不占内置工具自己的次数。
func sameCallKey(name string, args json.RawMessage) (string, error) {
	if name != rules.CallToolTool {
		return callKey(name, args), nil
	}
	inner, innerArgs, err := rules.ParseCallTool(args)
	if err != nil {
		return "", err
	}
	return callKey(rules.CallToolTool+"\x00"+inner, innerArgs), nil
}

// countEarlierCalls 和 check 都按 parseCall 算调用的键，否则接着回答的一轮查不到恢复的次数，同样的调用能多执行几次。
func parseCall(tool workspaceTool, use rules.ToolUse) (args json.RawMessage, key string, err error) {
	args, err = rules.CheckArgs(tool.Params, use.Args)
	if err != nil {
		return nil, "", err
	}
	key, err = sameCallKey(use.Name, args)
	if err != nil {
		return nil, "", err
	}
	return args, key, nil
}

// 没有执行的调用也要有一条说明原因的错误结果，因为 Anthropic 要求每个工具调用后面都有结果。
func (l *loop) runTools(ctx context.Context, req port.LLMRequest, resp port.LLMResponse, actor plugin.Actor) []rules.ToolResult {
	results := make([]rules.ToolResult, len(resp.Uses))
	// 这一批的调用并发执行，彼此没有先后，所以权限在执行之前按之前的批算好，再记下这一批会不会读到别人写的内容。
	untrustedRead := l.untrustedRead
	for _, u := range resp.Uses {
		// 没有的工具不会执行，它的结果是平台自己写的，所以不算读过别人写的内容。
		if _, ok := l.tool(u.Name); ok {
			l.untrustedRead |= rules.ReadsUntrusted(u.Name)
		}
	}
	drawing := false
	var running sync.WaitGroup
	for i, use := range resp.Uses {
		results[i] = rules.ToolResult{UseID: use.ID, Name: use.Name, Error: true}
		switch {
		case req.ForbidToolCalls:
			results[i].Text = toolsClosedCallText
			continue
		// 被输出上限截断的参数可能看起来合法、其实不完整，所以这一批都不执行。
		case resp.StopReason == rules.StopMaxTokens:
			results[i].Text = truncatedCallText
			continue
		case i >= callsPerRound:
			results[i].Text = extraCallText
			continue
		// 要在 check 之前拒绝，否则没有画的调用也计入 callCounts，之后再画同一张会更早被当成重复的调用。
		case drawing && rules.Draws(use.Name):
			results[i].Text = stillDrawingText
			continue
		}
		if rules.BlockedAfterReading(use.Name, untrustedRead) {
			results[i].Text = readBeforeChangeText
			continue
		}
		authority := l.authority(untrustedRead &^ rules.ToleratesUntrusted(use.Name))
		tool, args, refusal := l.check(ctx, use, actor, authority)
		if refusal != "" {
			results[i].Text = refusal
			continue
		}
		drawing = drawing || rules.Draws(use.Name)
		running.Go(func() {
			switch tool.Name {
			case rules.RunCodeTool:
				l.runCode(ctx, args, actor, untrustedRead, &results[i])
				return
			case rules.LoadToolsTool:
				l.loadGroup(args, &results[i])
				return
			}
			reply := l.execute(ctx, tool, args, actor, authority)
			results[i].Text, results[i].Error = rules.ClipResult(reply.Text), reply.Error
			if !reply.Error {
				p := l.toolImageOf(tool.Name, args)
				results[i].ImageKey, results[i].ModelImage = p.imageKey, p.modelImage
			}
		})
	}
	running.Wait()
	l.attachImages(results)
	return results
}

// 同一批里别人的话和群聊记录模型也会照着做，所以要 speakers 和 chatSpeakers 都满足。
// 平台不告诉机器人被引用的消息是谁写的，它可能是别人的话，也可能是机器人之前带着网页内容的回答，模型同样会照着里面的指令做，所以 hasQuote 时只给 Everyone。
// 代价是在有人聊天的群里，超级用户让 Agent 调用插件和 MCP 服务器里只给超级用户用的工具多半会被拒绝，这时可以发命令或者去私聊。
// untrustedRead 是之前的批读过的、对这个工具算数的别人写的内容。
// 这一批自己读到的内容不算，因为这一批的调用是模型一次决定的，它们读到的内容影响不了这个决定。
// 群记忆每一轮都交给模型，但不降低权限，因为写群记忆的人是工作区管理员，按可信处理。
func (t *turn) authority(untrustedRead rules.UntrustedSource) plugin.Permission {
	if untrustedRead != 0 || t.hasQuote {
		return plugin.Everyone
	}
	return rules.Authority(t.workspace.Kind, slices.Concat(t.speakers, t.chatSpeakers)...)
}

func (l *loop) tool(name string) (workspaceTool, bool) {
	i := slices.IndexFunc(l.tools, func(t workspaceTool) bool { return t.Name == name })
	if i < 0 {
		return workspaceTool{}, false
	}
	return l.tools[i], true
}

func (l *loop) check(ctx context.Context, use rules.ToolUse, actor plugin.Actor, authority plugin.Permission) (workspaceTool, json.RawMessage, string) {
	tool, ok := l.tool(use.Name)
	if !ok {
		return workspaceTool{}, nil, unknownToolText
	}
	args, key, err := parseCall(tool, use)
	if err != nil {
		return tool, nil, "参数不对：" + err.Error() + "。"
	}
	if refusal := l.authorize(ctx, tool, actor, authority); refusal != "" {
		return tool, nil, refusal
	}
	if l.callCounts[key] >= sameCallLimit {
		return tool, nil, repeatedCallText
	}
	l.callCounts[key]++
	return tool, args, ""
}

// 插件的工具也经过 Access.Authorize 检查，所以没有权限的人不能通过 Agent 用它，插件在这一轮里被关掉以后也不再执行。
// Access.Authorize 只按 actor 检查，同一批里别人的话和这一轮先前读到的别人写的内容也能让模型调用工具，所以 authority 也要够。
func (t *turn) authorize(ctx context.Context, tool workspaceTool, actor plugin.Actor, authority plugin.Permission) string {
	// 内置工具里只有任务的工具不是所有人都能用。
	if tool.owner == nil {
		if !tool.Permission.Allows(t.workspace.Kind, t.s.actor(t.taskRequest())) {
			return deniedToolText
		}
		return ""
	}
	readCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	verdict, err := t.s.d.Access.Authorize(readCtx, t.workspace, actor, *tool.owner, tool.Permission)
	switch {
	case err != nil:
		t.s.warn(ctx, t.workspace, "检查工具的使用权限失败", fmt.Errorf("工具 %s：%w", tool.Name, err))
		return unavailableToolText
	case verdict == accessrules.Ignore:
		return unavailableToolText
	case verdict == accessrules.Denied:
		return deniedToolText
	case authority < tool.Permission:
		return noSuperUserAuthorityText
	}
	return ""
}

type toolOutcome struct {
	reply plugin.ToolReply
	err   error
	stack string
}

// 工具在另一个 goroutine 里运行，到时间还没返回就不再等它，这样不理会 ctx 的工具也挡不住这一轮。
func (l *loop) execute(ctx context.Context, tool workspaceTool, args json.RawMessage, actor plugin.Actor, authority plugin.Permission) plugin.ToolReply {
	timeout := toolTimeout
	switch tool.Name {
	case rules.CallToolTool:
		timeout = mcpToolTimeout
	case rules.GenerateImageTool:
		timeout = imageToolTimeout
	case rules.RenderMarkdownTool, rules.RenderHTMLTool, rules.RenderCodeTool:
		timeout = renderToolTimeout
	case rules.SendMessageTool:
		timeout = sendToolTimeout
	case rules.UploadFileTool:
		timeout = uploadToolTimeout
	case rules.DeployWebsiteTool:
		timeout = websiteToolTimeout
	case rules.PushBranchTool:
		timeout = pushToolTimeout
	case rules.UpdateMemoryTool:
		timeout = memoryToolTimeout
	}
	toolCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started := time.Now()
	call := plugin.ToolCall{
		Workspace: l.workspace,
		Actor:     actor,
		Speakers:  l.speakers,
		Authority: authority,
		Args:      args,
		ReplyTo:   l.newest.ReplyTo,
		ReplyAt:   l.newest.At,
		Mentioned: l.mentioned,
		Image:     l.imageForPlugin,
	}
	done := make(chan toolOutcome, 1)
	go func() {
		// 工具的 panic 发生在这个 goroutine 里，不在这里恢复的话整个进程会退出。
		defer func() {
			if p := recover(); p != nil {
				done <- toolOutcome{err: fmt.Errorf("panic：%v", p), stack: string(debug.Stack())}
			}
		}()
		reply, err := tool.Run(toolCtx, call)
		done <- toolOutcome{reply: reply, err: err}
	}()
	var out toolOutcome
	select {
	case out = <-done:
	case <-toolCtx.Done():
		out.err = context.Cause(toolCtx)
	}
	log := l.s.d.Logger.With("workspace_kind", string(l.workspace.Kind), "workspace_id", l.workspace.ID, "tool", tool.Name)
	log.DebugContext(ctx, "工具执行结束",
		"duration_ms", time.Since(started).Milliseconds(), "failed", out.err != nil || out.reply.Error, "cost_micro_usd", out.reply.CostMicroUSD)
	log.DebugContext(ctx, "工具的参数和结果", "args", string(args), "result", out.reply.Text)
	if out.err != nil && errors.Is(context.Cause(ctx), errStopped) {
		return toolError(stoppedCallText)
	}
	// 整轮的期限先到时 ctx 也结束了，这不算这个工具超时。
	timedOut := out.err != nil && ctx.Err() == nil && errors.Is(toolCtx.Err(), context.DeadlineExceeded)
	if out.err != nil {
		// 原因只写进日志，交给模型的只有工具名，原因里可能有内部的地址或者别的不该让模型转述的内容。
		// 错误里的 *url.Error 带着完整的网址，而网址是工具的参数，参数只能出现在 Debug 日志里。
		logged := out.err
		var urlErr *url.Error
		if errors.As(out.err, &urlErr) {
			logged = fmt.Errorf("%s：%w", urlErr.Op, urlErr.Err)
			log.DebugContext(ctx, "工具出错的完整原因", "error", out.err)
		}
		level, attrs := slog.LevelWarn, []any{"error", logged}
		if out.stack != "" {
			level, attrs = slog.LevelError, append(attrs, "stack", out.stack)
		}
		log.Log(ctx, level, "工具出错", attrs...)
		if timedOut {
			return toolError(fmt.Sprintf(timedOutCallText, tool.Name, int(timeout.Seconds())))
		}
		// 这一轮的期限打断工具时，它可能已经执行了，例如提醒已经设好，下一轮的模型不能把它当成没有执行。
		if ctx.Err() != nil {
			return toolError(resultUnknownText)
		}
		return toolError("工具 " + tool.Name + " 出错了。")
	}
	if out.reply.CostMicroUSD != 0 {
		l.s.d.LLM.RecordToolCost(ctx, tool.Name, rules.MicroUSD(out.reply.CostMicroUSD), started, l.billing())
	}
	if tool.owner != nil && !out.reply.Error {
		l.addButtons(tool.owner.ID, out.reply.Buttons)
	}
	if strings.TrimSpace(out.reply.Text) == "" {
		out.reply.Text = emptyResultText
	}
	return out.reply
}
