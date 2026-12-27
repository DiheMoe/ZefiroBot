package port

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

var (
	ErrScriptBusy     = errors.New("同时运行的脚本太多，脚本没有运行")
	ErrScriptCPUSpent = errors.New("脚本的 CPU 时间用完了")
	ErrScriptCrashed  = errors.New("运行脚本的进程意外退出")
)

// 从脚本开始运行算起，包括等工具的时间。
const ScriptTimeLimit = 60 * time.Second

// Failure 是 Python 的报错，为空表示脚本没有出错。
// 出错或者超时以前打印的内容也在 Output 里。
// Truncated 表示打印的内容太长，Output 只有前面的部分。
type ScriptResult struct {
	Output    string
	Truncated bool
	Failure   string
	TimedOut  bool
}

// failure 不为空时，这次调用在脚本里抛出异常，failure 是它的文字。
type ScriptToolFunc func(ctx context.Context, tool string, args json.RawMessage) (data json.RawMessage, failure string)

type ScriptRunner interface {
	// Run 运行一段 Python 代码，tools 里的每个工具在代码里是一个同名的异步函数。
	// call 会在几个 goroutine 里同时调用，Run 返回以前它们都已经返回。
	// call 收到的名字和参数来自另一个进程，用之前要校验。
	// ctx 结束时脚本随即停止。
	// 拿不到脚本的结果时返回错误，能分辨的原因是 ErrScriptBusy、ErrScriptCPUSpent 和 ErrScriptCrashed。
	Run(ctx context.Context, code string, tools []agent.ToolDecl, call ScriptToolFunc) (ScriptResult, error)
}
