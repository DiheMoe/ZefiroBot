package script

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/selfexec"
	api "github.com/DiheMoe/ZefiroBot/protocol/script"
)

const (
	cpuSeconds  = 10
	outputLimit = 64 << 10
	errorLimit  = 4 << 10
)

// ChildMemory 交给 selfexec.Limit，C 库的线程栈没有用到的部分也算在里面。
// 实测 8 个工具同时调用时，还没有收到结果就已经映射了约 155 MiB。
const ChildMemory = 448 << 20

type Program struct {
	Source    string
	File      string
	Namespace string
	Tools     []string
	Timeout   time.Duration
	// 单位是字节。
	OutputLimit int
}

type Outcome struct {
	Output    string
	Truncated bool
	Error     string
	TimedOut  bool
}

// CallTool 会被几个 goroutine 同时调用。
type CallTool func(name string, args json.RawMessage) (data json.RawMessage, failure string)

type Engine interface {
	Exec(p Program, call CallTool) (Outcome, error)
}

// RunChild 在子进程里运行一段脚本，从 in 读 Request 和 CallResult，往 out 写 Message。
func RunChild(in io.Reader, out io.Writer, engine Engine, memory uint64) error {
	if err := limitSelf(memory); err != nil {
		return err
	}
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, api.MaxLine)
	if !lines.Scan() {
		return fmt.Errorf("读取脚本：%w", errors.Join(lines.Err(), io.ErrUnexpectedEOF))
	}
	var req api.Request
	if err := json.Unmarshal(lines.Bytes(), &req); err != nil {
		return fmt.Errorf("解析脚本：%w", err)
	}
	host := &parentLink{out: json.NewEncoder(out), waiting: map[int64]chan api.CallResult{}}
	host.out.SetEscapeHTML(false)
	go host.receive(lines)

	program := Program{File: programFile, Namespace: hostNamespace, Timeout: api.MaxDuration, OutputLimit: outputLimit}
	for _, t := range req.Tools {
		program.Tools = append(program.Tools, t.Name)
	}
	var added int
	program.Source, added = wrap(req.Code, req.Tools)
	outcome, err := engine.Exec(program, host.call)
	if err != nil {
		return err
	}
	done := api.Done{Status: api.Finished, Output: strings.ToValidUTF8(outcome.Output, "\uFFFD"), Truncated: outcome.Truncated}
	switch {
	case outcome.TimedOut:
		done.Status = api.TimedOut
	case outcome.Error != "":
		done.Status, done.Error = api.Failed, shorten(unwrapTrace(outcome.Error, added))
	}
	return host.send(api.Message{Done: &done})
}

// 报错的开头写着位置，最后写着原因，所以截掉的是中间。
func shorten(s string) string {
	if len(s) <= errorLimit {
		return s
	}
	const half = errorLimit / 2
	return strings.ToValidUTF8(s[:half], "") + "\n…\n" + strings.ToValidUTF8(s[len(s)-half:], "")
}

// RLIMIT_CPU 的软上限等于硬上限时，内核直接用 SIGKILL 结束进程，Go 的运行时会忽略软上限的 SIGXCPU。
// oom_score_adj 调到最高，容器的内存用完时内核先杀子进程，不杀常驻进程。
func limitSelf(memory uint64) error {
	if err := syscall.Setrlimit(syscall.RLIMIT_CPU, &syscall.Rlimit{Cur: cpuSeconds, Max: cpuSeconds}); err != nil {
		return fmt.Errorf("限制 CPU 时间：%w", err)
	}
	if err := selfexec.Limit(memory); err != nil {
		return fmt.Errorf("限制内存：%w", err)
	}
	if err := os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0); err != nil {
		return fmt.Errorf("调高 oom_score_adj：%w", err)
	}
	// 不设的话，C 库崩溃时宿主机可能把带着聊天内容的内存转储存到磁盘上。
	// 设了以后自己也写不了 /proc/self/oom_score_adj，所以放在它后面。
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		return fmt.Errorf("禁止内存转储：%w", errno)
	}
	return nil
}

type parentLink struct {
	sending sync.Mutex
	out     *json.Encoder

	mu      sync.Mutex
	lastID  int64
	waiting map[int64]chan api.CallResult
}

func (h *parentLink) send(m api.Message) error {
	h.sending.Lock()
	defer h.sending.Unlock()
	return h.out.Encode(m)
}

func (h *parentLink) call(name string, args json.RawMessage) (json.RawMessage, string) {
	if len(args) > api.MaxArgs {
		return nil, fmt.Sprintf("参数太长，最多 %d 字节。", api.MaxArgs)
	}
	answer := make(chan api.CallResult, 1)
	h.mu.Lock()
	h.lastID++
	id := h.lastID
	h.waiting[id] = answer
	h.mu.Unlock()
	if err := h.send(api.Message{Call: &api.Call{ID: id, Name: name, Args: args}}); err != nil {
		return nil, "调用没有发出去。"
	}
	r := <-answer
	return r.Data, r.Error
}

// 主程序断开以后常驻进程会杀掉这个子进程，所以读到结尾时不用叫醒还在等结果的调用。
func (h *parentLink) receive(lines *bufio.Scanner) {
	for lines.Scan() {
		var r api.CallResult
		if json.Unmarshal(lines.Bytes(), &r) != nil {
			continue
		}
		h.mu.Lock()
		answer, ok := h.waiting[r.ID]
		delete(h.waiting, r.ID)
		h.mu.Unlock()
		if ok {
			answer <- r
		}
	}
}
