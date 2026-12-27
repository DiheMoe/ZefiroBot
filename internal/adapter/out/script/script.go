package script

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	api "github.com/DiheMoe/ZefiroBot/protocol/script"
)

const (
	dialTimeout = 5 * time.Second
	// 脚本到时间以后，留给脚本服务报告的时间。
	reportTime         = 5 * time.Second
	maxConcurrentCalls = 8
)

// 模型看到的时间上限和脚本服务实际用的要相等。
const (
	_ = uint(port.ScriptTimeLimit - api.MaxDuration)
	_ = uint(api.MaxDuration - port.ScriptTimeLimit)
)

// 不带上收到的内容，因为里面可能有聊天内容，而这个错误会记进 Warn 日志。
var errBadLine = errors.New("脚本服务发来的一行不符合协议")

type Client struct {
	addr string
}

func New(addr string) *Client {
	return &Client{addr: addr}
}

func (c *Client) Run(ctx context.Context, code string, tools []agentrules.ToolDecl, call port.ScriptToolFunc) (port.ScriptResult, error) {
	ctx, cancel := context.WithTimeout(ctx, api.MaxQueueWait+api.MaxDuration+reportTime)
	defer cancel()
	// 脚本结束时可能还有调用没有返回，例如 gather 里的一个先失败了。
	// 要等它们做完再取消 ctx，因为搜索中途取消时照样花了钱，却不会记账。
	var calls sync.WaitGroup
	defer calls.Wait()
	conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return port.ScriptResult{}, fmt.Errorf("连接脚本服务：%w", err)
	}
	defer func() { _ = conn.Close() }()
	context.AfterFunc(ctx, func() { _ = conn.Close() })

	var sending sync.Mutex
	lines := json.NewEncoder(conn)
	// 不关掉的话，一个 < 会变成 6 个字节，大的结果就超过了协议里一行的上限。
	lines.SetEscapeHTML(false)
	send := func(v any) error {
		sending.Lock()
		defer sending.Unlock()
		return lines.Encode(v)
	}
	if err := send(requestOf(code, tools)); err != nil {
		return port.ScriptResult{}, fmt.Errorf("发送脚本：%w", err)
	}

	// 脚本能不停地发起调用，到了 maxConcurrentCalls 就先不读它发来的内容。
	slots := make(chan struct{}, maxConcurrentCalls)
	received := bufio.NewScanner(conn)
	received.Buffer(nil, api.MaxLine)
	for received.Scan() {
		var m api.Message
		if err := json.Unmarshal(received.Bytes(), &m); err != nil {
			return port.ScriptResult{}, errBadLine
		}
		if m.Done != nil {
			return resultOf(*m.Done)
		}
		if m.Call == nil || len(m.Call.Args) > api.MaxArgs {
			return port.ScriptResult{}, errBadLine
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return port.ScriptResult{}, context.Cause(ctx)
		}
		calls.Go(func() {
			defer func() { <-slots }()
			data, failure := call(ctx, m.Call.Name, m.Call.Args)
			// 发不出去时连接已经断了，读的一边会返回。
			_ = send(api.CallResult{ID: m.Call.ID, Data: data, Error: failure})
		})
	}
	if ctx.Err() != nil {
		return port.ScriptResult{}, context.Cause(ctx)
	}
	return port.ScriptResult{}, errors.Join(port.ErrScriptCrashed, received.Err())
}

func requestOf(code string, tools []agentrules.ToolDecl) api.Request {
	req := api.Request{Code: code, Tools: make([]api.Tool, len(tools))}
	for i, t := range tools {
		req.Tools[i] = api.Tool{Name: t.Name, Params: make([]api.Param, len(t.Params))}
		for j, p := range t.Params {
			req.Tools[i].Params[j] = api.Param{Name: p.Name, Required: p.Required}
		}
	}
	return req
}

func resultOf(d api.Done) (port.ScriptResult, error) {
	switch d.Status {
	case api.Finished, api.Failed, api.TimedOut:
		return port.ScriptResult{Output: d.Output, Truncated: d.Truncated, Failure: d.Error, TimedOut: d.Status == api.TimedOut}, nil
	case api.CPUSpent:
		return port.ScriptResult{}, port.ErrScriptCPUSpent
	case api.Busy:
		return port.ScriptResult{}, port.ErrScriptBusy
	case api.Crashed:
		return port.ScriptResult{}, port.ErrScriptCrashed
	}
	return port.ScriptResult{}, errBadLine
}
