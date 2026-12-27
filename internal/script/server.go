package script

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/selfexec"
	api "github.com/DiheMoe/ZefiroBot/protocol/script"
)

// ChildCommand 是运行一段脚本的子命令，子进程用它调用 RunChild。
const ChildCommand = "run"

const (
	concurrency = 2
	// 子进程自己会在 MaxDuration 时结束脚本，多给的时间留给它报告结果。
	childGrace = 2 * time.Second
	writeWait  = 5 * time.Second
	// 内核按时钟节拍累计 CPU 时间，和 ProcessState 里的差几十毫秒，所以被杀时看到的可能还不到 cpuSeconds。
	cpuSpentThreshold = (cpuSeconds - 1) * time.Second
)

type Server struct {
	slots  chan struct{}
	logger *slog.Logger
}

func NewServer(logger *slog.Logger) *Server {
	return &Server{slots: make(chan struct{}, concurrency), logger: logger}
}

// Serve 在 ln 关闭以后不再接受新的连接，等正在运行的脚本结束才返回。
// ctx 结束时杀掉还在运行的脚本。
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	var running sync.WaitGroup
	defer running.Wait()
	for {
		conn, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("接受连接：%w", err)
		}
		running.Go(func() {
			defer func() { _ = conn.Close() }()
			s.handle(ctx, conn)
		})
	}
}

func (s *Server) handle(ctx context.Context, conn net.Conn) {
	queue := time.NewTimer(api.MaxQueueWait)
	defer queue.Stop()
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-queue.C:
		sendDone(conn, api.Done{Status: api.Busy})
		return
	case <-ctx.Done():
		return
	}
	started := time.Now()
	done, sent, err := s.runChild(ctx, conn)
	if !sent {
		sendDone(conn, done)
	}
	s.logger.DebugContext(ctx, "脚本运行结束", "status", string(done.Status), "duration_ms", time.Since(started).Milliseconds())
	if err != nil {
		s.logger.WarnContext(ctx, "运行脚本的子进程意外退出", "error", err)
	}
}

func sendDone(conn net.Conn, done api.Done) {
	// Done 里只有字符串和布尔值，编码不会失败。
	line, _ := json.Marshal(api.Message{Done: &done})
	_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
	_, _ = conn.Write(append(line, '\n'))
}

var (
	errHungUp   = errors.New("主程序关闭了连接或者不再读")
	errNoReport = errors.New("子进程没有报告结果就退出了")
)

// runChild 返回的 sent 是 true 时，不用再给主程序发 Done，因为子进程已经发过了，或者主程序已经断开。
func (s *Server) runChild(ctx context.Context, conn net.Conn) (done api.Done, sent bool, err error) {
	done = api.Done{Status: api.Crashed}
	ctx, stop := context.WithTimeout(ctx, api.MaxDuration+childGrace)
	defer stop()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	cmd, stderr, err := selfexec.Command(ctx, ChildCommand)
	if err != nil {
		return done, false, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return done, false, fmt.Errorf("建立子进程的标准输入：%w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return done, false, fmt.Errorf("建立子进程的标准输出：%w", err)
	}
	if err := cmd.Start(); err != nil {
		return done, false, fmt.Errorf("启动子进程：%w", err)
	}
	go func() {
		_, err := io.Copy(stdin, conn)
		// 子进程先退出时写不进 stdin，这不表示主程序断开了。
		if !errors.Is(err, syscall.EPIPE) && !errors.Is(err, os.ErrClosed) {
			cancel(errHungUp)
		}
	}()
	reported, forwardErr := forward(conn, stdout)
	if reported != nil || forwardErr != nil {
		cancel(forwardErr)
	}
	waitErr := cmd.Wait()
	switch {
	case reported != nil:
		return *reported, true, nil
	case errors.Is(context.Cause(ctx), errHungUp):
		return done, true, nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return api.Done{Status: api.TimedOut}, false, nil
	case cmd.ProcessState.UserTime()+cmd.ProcessState.SystemTime() >= cpuSpentThreshold:
		return api.Done{Status: api.CPUSpent}, false, nil
	}
	// 解释器崩溃时会把正在处理的文字也打印出来，里面可能有聊天内容，所以只写进 Debug 日志。
	s.logger.DebugContext(ctx, "子进程意外退出时标准错误的开头", "stderr", stderr.String())
	return done, false, errors.Join(errNoReport, waitErr, forwardErr)
}

func forward(conn net.Conn, stdout io.Reader) (*api.Done, error) {
	lines := bufio.NewScanner(stdout)
	lines.Buffer(nil, api.MaxLine)
	for lines.Scan() {
		var m api.Message
		if err := json.Unmarshal(lines.Bytes(), &m); err != nil {
			return nil, errors.New("子进程写的一行不是合法的 JSON")
		}
		_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
		if _, err := conn.Write(append(lines.Bytes(), '\n')); err != nil {
			return nil, errHungUp
		}
		if m.Done != nil {
			return m.Done, nil
		}
	}
	return nil, lines.Err()
}
