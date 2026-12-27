package selfexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"
)

const (
	// Go 的运行时崩溃时先写出错的原因，后面跟着几 KB 的调用栈，所以留下开头的部分。
	stderrHead = 512
	waitDelay  = time.Second
)

var errTooMuchOutput = errors.New("子进程的输出太多")

// Limit 要在子进程的子命令一开始调用。
// RLIMIT_DATA 管的是私有的可写映射，映射的总量过了上限以后，内核拒绝它再增长，子进程的运行时要不到内存就崩溃退出。
// 发布构建一启动就映射了七八十 MiB，几乎都没有真正用到，但它们也算在上限里，所以 memory 不能太小。
func Limit(memory uint64) error {
	if err := syscall.Setrlimit(syscall.RLIMIT_DATA, &syscall.Rlimit{Cur: memory, Max: memory}); err != nil {
		return err
	}
	// 软上限低一些，堆接近硬上限之前 GC 就会更勤快地回收。
	debug.SetMemoryLimit(int64(memory) / 4 * 3)
	// 子进程只用一个核，在被杀掉之前也占不满服务器所有的核。
	runtime.GOMAXPROCS(1)
	return nil
}

// Command 返回还没有启动的子进程和它标准错误的开头。
// 子进程的环境变量是空的，这样它拿不到任何 key 和凭证。
func Command(ctx context.Context, args ...string) (*exec.Cmd, *HeadBuffer, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, nil, fmt.Errorf("找到自己的可执行文件：%w", err)
	}
	cmd := exec.CommandContext(ctx, self, args...)
	cmd.Env = []string{}
	stderr := &HeadBuffer{max: stderrHead}
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	return cmd, stderr, nil
}

func Run(ctx context.Context, stdin io.Reader, maxOut int, args ...string) ([]byte, error) {
	cmd, stderr, err := Command(ctx, args...)
	if err != nil {
		return nil, err
	}
	cmd.Stdin = stdin
	out := &cappedBuffer{max: maxOut}
	cmd.Stdout = out
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动子进程：%w", err)
	}
	err = cmd.Wait()
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, fmt.Errorf("%w，标准错误的开头：%q", err, stderr)
	}
	return out.buf.Bytes(), nil
}

// cappedBuffer 不内嵌 bytes.Buffer，否则 io.Copy 会改用 Buffer.ReadFrom，绕过 Write 里的上限。
type cappedBuffer struct {
	buf bytes.Buffer
	max int
}

// 写满以后返回错误，os/exec 随即关掉管道，子进程再写就会因为 SIGPIPE 退出。
func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		return 0, errTooMuchOutput
	}
	return b.buf.Write(p)
}

// HeadBuffer 写满以后照样收下再丢掉，不返回错误，否则子进程写调用栈时会因为 SIGPIPE 退出，退出状态就看不出原来的死因了。
type HeadBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *HeadBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *HeadBuffer) String() string { return b.buf.String() }
