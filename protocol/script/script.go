// Package script 是主程序和脚本服务之间的协议。
//
// 一段脚本用一条 TCP 连接，两个方向都是一行一个 JSON，一行最多 MaxLine 字节。
// 主程序先发一个 Request，然后对收到的每个 Call 发一个 CallResult，几个 Call 的 CallResult 不用按顺序。
// 脚本服务最后发一个 Done，再关闭连接。
// 主程序不要这段脚本了就关闭连接，脚本服务随即杀掉它。
package script

import (
	"encoding/json"
	"time"
)

const (
	MaxLine = 2 << 20
	// 一次调用的 Args 的字节数。
	MaxArgs = 64 << 10
	// 从脚本开始运行算起，包括等工具的时间。
	MaxDuration = 60 * time.Second
	// 同时运行的脚本满了时，新来的最多等这么久。
	MaxQueueWait = 10 * time.Second
)

type Request struct {
	Code  string `json:"code"`
	Tools []Tool `json:"tools"`
}

// Name 和参数的 Name 在脚本里是函数名和参数名，所以必须是合法的 Python 标识符，不能是关键字。
type Tool struct {
	Name   string  `json:"name"`
	Params []Param `json:"params"`
}

type Param struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
}

// Message 是脚本服务发的一行，两个字段里只有一个不是 nil。
type Message struct {
	Call *Call `json:"call,omitempty"`
	Done *Done `json:"done,omitempty"`
}

type Call struct {
	ID   int64           `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// Error 不为空时，这次调用在脚本里抛出 RuntimeError，Error 是它的文字。
type CallResult struct {
	ID    int64           `json:"id"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

type Status string

const (
	Finished Status = "finished"
	// 脚本自己出错，Error 是 Python 的报错。
	Failed   Status = "failed"
	TimedOut Status = "timed_out"
	CPUSpent Status = "cpu_spent"
	// 子进程意外退出，多半是内存不够。
	Crashed Status = "crashed"
	// 排队超过了 MaxQueueWait，脚本没有运行。
	Busy Status = "busy"
)

// CPUSpent、Crashed 和 Busy 时没有 Output。
// Truncated 表示 Output 太长，只留下了前面的部分。
// Error 太长时截掉中间的部分。
type Done struct {
	Status    Status `json:"status"`
	Output    string `json:"output,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`
}
