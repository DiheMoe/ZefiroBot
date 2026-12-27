package bwrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/runner"
)

const (
	writeTimeout = 10 * time.Second
	frameSize    = 32 << 10
	// bwrap 把沙箱的 1 号进程的进程号和退出码写进这个文件描述符，它是 exec.Cmd 的 ExtraFiles 里的第一个。
	statusFD = "3"
)

type process struct {
	group  cgroup
	stdin  *os.File
	output [2]*os.File
	frames chan runner.Frame
	closed chan struct{}
	close  sync.Once

	// ready 在 init 有值以后关掉，bwrap 没能启动沙箱时它一直不关。
	ready chan struct{}
	init  *os.Process
	// exit 在 done 关掉以后才能读，这时 cgroup 里已经没有进程。
	done chan struct{}
	exit runner.Exit
}

type status struct {
	ChildPID int  `json:"child-pid"`
	ExitCode *int `json:"exit-code"`
}

// launch 把 bwrap 直接启动在 group 里，所以沙箱里的每个进程从一开始就受它的限制。
// env 里有凭证，它经由环境变量传给 bwrap，不写进参数。
func launch(group cgroup, args, env []string, interactive bool) (_ *process, err error) {
	p := &process{
		group:  group,
		frames: make(chan runner.Frame),
		closed: make(chan struct{}),
		ready:  make(chan struct{}),
		done:   make(chan struct{}),
	}
	var theirs []*os.File
	defer func() {
		for _, f := range theirs {
			_ = f.Close()
		}
		if err != nil {
			_ = p.Close()
		}
	}()
	pipe := func() (r, w *os.File, err error) {
		if r, w, err = os.Pipe(); err != nil {
			err = fmt.Errorf("建管道：%w", err)
		}
		return r, w, err
	}
	dir, err := os.Open(string(group))
	if err != nil {
		return nil, fmt.Errorf("打开 cgroup：%w", err)
	}
	theirs = append(theirs, dir)
	cmd := exec.Command("bwrap", append([]string{"--json-status-fd", statusFD}, args...)...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(dir.Fd())}
	if interactive {
		r, w, err := pipe()
		if err != nil {
			return nil, err
		}
		theirs, cmd.Stdin, p.stdin = append(theirs, r), r, w
	}
	for i, out := range []*io.Writer{&cmd.Stdout, &cmd.Stderr} {
		r, w, err := pipe()
		if err != nil {
			return nil, err
		}
		theirs, *out, p.output[i] = append(theirs, w), w, r
	}
	statuses, w, err := pipe()
	if err != nil {
		return nil, err
	}
	theirs, cmd.ExtraFiles = append(theirs, w), []*os.File{w}
	if err := cmd.Start(); err != nil {
		_ = statuses.Close()
		return nil, fmt.Errorf("启动 bwrap：%w", err)
	}
	go p.pump()
	go p.supervise(cmd, statuses)
	return p, nil
}

// supervise 在 bwrap 退出以后结束 cgroup 里余下的进程，因为 bwrap 可能先被内核因内存超限杀掉，留下沙箱自己在跑。
func (p *process) supervise(cmd *exec.Cmd, statuses *os.File) {
	var code *int
	read := make(chan struct{})
	go func() {
		defer close(read)
		defer func() { _ = statuses.Close() }()
		for decoder := json.NewDecoder(statuses); ; {
			var s status
			if decoder.Decode(&s) != nil {
				return
			}
			if s.ChildPID != 0 {
				// 在 Linux 上 FindProcess 拿到的是 pidfd，沙箱退出以后不会发信号给后来用上同一个进程号的进程。
				p.init, _ = os.FindProcess(s.ChildPID)
				close(p.ready)
			}
			if s.ExitCode != nil {
				code = s.ExitCode
			}
		}
	}()
	_ = cmd.Wait()
	_ = p.group.kill()
	p.group.waitEmpty()
	<-read
	p.exit = runner.Exit{OutOfMemory: p.group.outOfMemory()}
	switch state := cmd.ProcessState.Sys().(syscall.WaitStatus); {
	case state.Signaled():
		p.exit.Ending, p.exit.Code = runner.NotSaved, 128+int(state.Signal())
	case code == nil:
		// bwrap 没写出 exit-code 说明 task.sh 还没运行起来，不能当成编码代理失败。
		p.exit.Ending, p.exit.Code = runner.NotPrepared, state.ExitStatus()
	default:
		p.exit.Ending, p.exit.Code = ending(*code), *code
	}
	close(p.done)
}

// task.sh 自己退出时只用 0、1、3 和 4，4 和被信号杀掉的退出码一样都是没有存全。
func ending(code int) runner.Ending {
	switch code {
	case 0:
		return runner.Finished
	case 1:
		return runner.AgentFailed
	case 3:
		return runner.NotPrepared
	}
	return runner.NotSaved
}

func (p *process) pump() {
	var reading sync.WaitGroup
	for i, f := range p.output {
		reading.Go(func() {
			for {
				data := make([]byte, frameSize)
				n, err := f.Read(data)
				if n > 0 {
					select {
					case p.frames <- runner.Frame{Stderr: i == 1, Data: data[:n]}:
					case <-p.closed:
						return
					}
				}
				if err != nil {
					return
				}
			}
		})
	}
	reading.Wait()
	close(p.frames)
}

func (p *process) Next() (runner.Frame, error) {
	select {
	case <-p.closed:
		return runner.Frame{}, os.ErrClosed
	case frame, ok := <-p.frames:
		if !ok {
			return runner.Frame{}, io.EOF
		}
		return frame, nil
	}
}

// 沙箱里的进程不读标准输入时，写会一直堵着，所以每次写都有期限。
func (p *process) Write(data []byte) (int, error) {
	_ = p.stdin.SetWriteDeadline(time.Now().Add(writeTimeout))
	return p.stdin.Write(data)
}

func (p *process) CloseWrite() error {
	return p.stdin.Close()
}

func (p *process) Close() error {
	p.close.Do(func() {
		close(p.closed)
		for _, f := range []*os.File{p.stdin, p.output[0], p.output[1]} {
			if f != nil {
				_ = f.Close()
			}
		}
	})
	return nil
}

func (p *process) interrupt(ctx context.Context) error {
	select {
	case <-p.ready:
	case <-p.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := p.init.Signal(syscall.SIGINT); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

func (p *process) wait(ctx context.Context) (runner.Exit, error) {
	select {
	case <-p.done:
		return p.exit, nil
	case <-ctx.Done():
		return runner.Exit{}, ctx.Err()
	}
}
