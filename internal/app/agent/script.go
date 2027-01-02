package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	noOutputText        = "（脚本运行完了，没有打印任何内容。要看的内容用 print 打印出来。）"
	outputCutText       = "（打印的内容太长，只留下了前面的部分）\n"
	scriptFailedText    = "脚本出错了：\n"
	scriptCPUText       = "脚本的计算量太大，CPU 时间用完了，已经停止，之前打印的内容也没有留下。"
	scriptCrashedText   = "脚本意外退出了，多半是内存不够，之前打印的内容也没有留下。可以少取一些数据再试。"
	scriptBusyText      = "现在同时运行的脚本太多，这段脚本没有运行。可以直接调用工具，或者稍后再试。"
	scriptBrokenText    = "现在运行不了脚本，请直接调用工具。"
	scriptOverranText   = "这一轮的时间用完了，脚本没有运行完就停止了。"
	scriptRunawayText   = "这一轮的脚本调用工具的次数远远超过了上限，已经停止。"
	notScriptableText   = "脚本里没有这个工具。"
	noScriptDataText    = "这个工具没有给出脚本能用的结果。"
	scriptDataLargeText = "这次的结果太大，脚本里用不了。请缩小范围，或者在脚本外面直接调用。"
)

// 正常的脚本一次并发很多调用时，也会有一些超过上限，所以要超过很多才停掉它。
const runawayCalls = 5 * rules.ScriptCallLimit

var errTooManyCalls = errors.New("脚本调用工具的次数远远超过了上限")

var (
	scriptTooLongText  = fmt.Sprintf("代码太长，没有运行，最多 %d KiB。", rules.ScriptCodeLimit>>10)
	scriptTimedOutText = fmt.Sprintf("脚本运行了 %d 秒还没有结束，已经停止。", int(port.ScriptTimeLimit.Seconds()))
	scriptSpentText    = fmt.Sprintf("这一轮的脚本已经调用了 %d 次工具，不能再调用了。", rules.ScriptCallLimit)
)

const runCodeDescription = "运行一段 Python 脚本，循环、并发或者一步接一步地调用工具，再处理结果。" +
	"批量查询，要对结果计算、排序或统计，只需要大量结果里的一部分，或者后一步要用前一步的结果时用，只调用一两次时直接调用。" +
	"只有 print 打印的内容会交给你，所以在脚本里算好，只打印回答要用的数据。"

var codeParamDescription = fmt.Sprintf(`要运行的代码。

- 下面的函数就是同名的工具，参数的意思也一样，都要写 await。几个调用同时执行时先写 import asyncio，再用 asyncio.gather，最多同时执行 8 个，多的自动排队。
- 调用失败时抛出 RuntimeError，不想让整段脚本停下就用 try 接住。
- 最多运行 %d 秒，一轮里所有脚本一共最多调用 %d 次工具，打印的内容最多交给你 %d 字。
- 不能联网、读写文件和安装第三方库，变量不会留到下一段脚本。
- call_tool 在脚本里只能调用 MCP 服务器声明为只读的工具，arguments 可以直接写成字典。不知道返回什么结构时，先只调用一次并完整打印，看清以后再批量调用。
- 只支持常用的 Python。不支持 async with、yield、del、sys.exit、自定义的异常类、gather 的 return_exceptions，re.sub 的替换内容不能是函数。没有 enum、zoneinfo、html、calendar、logging。asyncio 只有 gather、wait、sleep、create_task 和 run。

能用的函数和它们的返回值：`, int(port.ScriptTimeLimit.Seconds()), rules.ScriptCallLimit, rules.ToolResultLimit)

func runCodeTool(tools []workspaceTool) plugin.Tool {
	var b strings.Builder
	b.WriteString(codeParamDescription)
	for _, t := range tools {
		if t.Returns != "" {
			fmt.Fprintf(&b, "\n\n%s\n%s", signature(t.Tool), t.Returns)
		}
	}
	return plugin.Tool{
		Name:        rules.RunCodeTool,
		Description: runCodeDescription,
		Params:      []plugin.Param{{Name: "code", Description: b.String(), Type: plugin.ParamString, Required: true}},
		Permission:  plugin.Everyone,
	}
}

// 脚本服务把必填的参数排在前面，这里的顺序要和它一样，因为模型可能按位置传参数。
func signature(t plugin.Tool) string {
	var required, optional []string
	for _, p := range t.Params {
		if p.Required {
			required = append(required, p.Name)
		} else {
			optional = append(optional, p.Name+"=None")
		}
	}
	return "await " + t.Name + "(" + strings.Join(slices.Concat(required, optional), ", ") + ")"
}

type scriptRun struct {
	l     *loop
	actor plugin.Actor
	// 脚本开始以前读过的别人写的内容。
	// 脚本自己读到的不算，因为代码在读到它们之前就写好了，它们改不了脚本调用哪些工具。
	// 它们还能成为后面调用的参数，所以脚本里只能用只读的工具。
	untrustedBefore rules.UntrustedSource
	tools           []workspaceTool

	stop context.CancelCauseFunc

	mu    sync.Mutex
	seen  rules.SeenLinks
	calls []rules.ScriptCall
}

func (l *loop) runCode(ctx context.Context, args json.RawMessage, actor plugin.Actor, untrustedBefore rules.UntrustedSource, result *rules.ToolResult) {
	code, err := rules.ScriptCode(args)
	if err != nil {
		result.Text = "参数不对。"
		return
	}
	if len(code) > rules.ScriptCodeLimit {
		result.Text = scriptTooLongText
		return
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	r := &scriptRun{l: l, actor: actor, untrustedBefore: untrustedBefore, stop: stop, seen: rules.SeenLinks{}}
	r.tools = r.readOnlyTools()
	decls := make([]rules.ToolDecl, len(r.tools))
	for i, t := range r.tools {
		decls[i] = rules.ToolDecl{Name: t.Name, Description: t.Description, Params: t.Params}
	}
	log := l.s.d.Logger.With("workspace_kind", string(l.workspace.Kind), "workspace_id", l.workspace.ID)
	started := time.Now()
	out, err := l.s.d.Scripts.Run(ctx, code, decls, r.call)
	log.DebugContext(ctx, "脚本运行结束", "duration_ms", time.Since(started).Milliseconds(), "calls", len(r.calls), "error", err)
	log.DebugContext(ctx, "脚本的代码和输出", "code", code, "output", out.Output, "failure", out.Failure)
	var text string
	switch {
	case err == nil:
		text, result.Error = scriptText(out)
	case errors.Is(context.Cause(ctx), errStopped):
		text = stoppedCallText
	case errors.Is(context.Cause(ctx), errTooManyCalls):
		text = scriptRunawayText
	case ctx.Err() != nil:
		text = scriptOverranText
	case errors.Is(err, port.ErrScriptBusy):
		text = scriptBusyText
		log.WarnContext(ctx, "运行脚本失败", "error", err)
	case errors.Is(err, port.ErrScriptCPUSpent):
		text = scriptCPUText
	case errors.Is(err, port.ErrScriptCrashed):
		text = scriptCrashedText
		log.WarnContext(ctx, "运行脚本失败", "error", err)
	default:
		text = scriptBrokenText
		log.WarnContext(ctx, "运行脚本失败", "error", err)
	}
	result.Text = rules.ClipResult(text)
	result.Script = &rules.ScriptRecord{Links: r.seen.Printed(result.Text), Calls: r.calls}
}

// 出了什么事写在输出前面，因为太长的结果从末尾截断。
func scriptText(out port.ScriptResult) (text string, failed bool) {
	printed := strings.TrimSpace(out.Output) != ""
	if out.Truncated {
		out.Output = outputCutText + out.Output
	}
	switch {
	case out.TimedOut:
		text = scriptTimedOutText
	case out.Failure != "":
		text = scriptFailedText + strings.TrimSpace(out.Failure)
	case !printed:
		return noOutputText, false
	default:
		return out.Output, false
	}
	if printed {
		text += "\n\n在这之前打印的内容：\n" + out.Output
	}
	return text, true
}

func (r *scriptRun) readOnlyTools() []workspaceTool {
	var tools []workspaceTool
	for _, t := range r.l.tools {
		switch {
		case t.Returns == "":
			continue
		case t.Name == rules.WebFetchTool:
			t.Run = func(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
				return r.l.webFetch(ctx, call, r.mentions, true)
			}
		case t.Name == rules.CallToolTool:
			t.Run = func(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
				return r.l.callTool(ctx, call, true)
			}
		}
		tools = append(tools, t)
	}
	return tools
}

func (r *scriptRun) mentions(link string) bool {
	r.mu.Lock()
	seen := r.seen.Has(link)
	r.mu.Unlock()
	return seen || r.l.mentions(link)
}

func (r *scriptRun) call(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, string) {
	if n := r.l.scriptCalls.Add(1); n > rules.ScriptCallLimit {
		// 脚本可能接住每次的报错，不停地重试。
		if n > runawayCalls {
			r.stop(errTooManyCalls)
		}
		return nil, scriptSpentText
	}
	i := slices.IndexFunc(r.tools, func(t workspaceTool) bool { return t.Name == name })
	if i < 0 {
		return nil, notScriptableText
	}
	r.mu.Lock()
	n := len(r.calls)
	r.calls = append(r.calls, rules.NewScriptCall(name, args))
	r.mu.Unlock()
	started := time.Now()
	data, failure := r.execute(ctx, r.tools[i], args)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls[n].Error, r.calls[n].Duration = failure != "", time.Since(started)
	if failure == "" {
		r.seen.Collect(name, data)
	}
	return data, failure
}

func (r *scriptRun) execute(ctx context.Context, tool workspaceTool, args json.RawMessage) (data json.RawMessage, failure string) {
	args, err := rules.CheckArgs(tool.Params, rules.ScriptArgs(tool.Name, args))
	if err != nil {
		return nil, "参数不对：" + err.Error() + "。"
	}
	authority := r.l.authority(r.untrustedBefore &^ rules.ToleratesUntrusted(tool.Name))
	if refusal := r.l.authorize(ctx, tool, r.actor, authority); refusal != "" {
		return nil, refusal
	}
	reply := r.l.execute(ctx, tool, args, r.actor, authority)
	switch {
	case reply.Error:
		return nil, rules.ClipResult(reply.Text)
	case reply.Data == nil:
		r.l.s.d.Logger.ErrorContext(ctx, "工具写了 Returns，成功的结果却没有 Data", "tool", tool.Name)
		return nil, noScriptDataText
	case len(reply.Data) > rules.ScriptDataLimit:
		return nil, scriptDataLargeText
	}
	return reply.Data, ""
}
