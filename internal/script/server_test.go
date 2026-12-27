package script_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/script"
	api "github.com/DiheMoe/ZefiroBot/protocol/script"
)

// 测试程序自己就是子进程的可执行文件。
// 带 nanocell 标签时 engine 换成真的，见 nanocell_test.go。
var engine script.Engine = fakeEngine{}

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == script.ChildCommand {
		if err := script.RunChild(os.Stdin, os.Stdout, engine, childMemory); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeEngine struct{}

const overlong = "写出太长的一行"

func (fakeEngine) Exec(p script.Program, call script.CallTool) (script.Outcome, error) {
	if strings.Contains(p.Source, overlong) {
		return script.Outcome{Output: strings.Repeat("x", 2*api.MaxLine)}, nil
	}
	pid := strconv.Itoa(os.Getpid())
	_, failure := call("pid", json.RawMessage(pid))
	if failure != "" {
		os.Exit(3)
	}
	return script.Outcome{Output: pid}, nil
}

type client struct {
	t     *testing.T
	conn  net.Conn
	lines *bufio.Scanner
}

func startServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- script.NewServer(slog.New(slog.DiscardHandler)).Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
		if err := <-served; err != nil {
			t.Error(err)
		}
	})
	return ln.Addr().String()
}

func start(t *testing.T, addr, code string, tools ...api.Tool) *client {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	c := &client{t: t, conn: conn, lines: bufio.NewScanner(conn)}
	c.lines.Buffer(nil, api.MaxLine)
	c.send(api.Request{Code: code, Tools: tools})
	return c
}

func (c *client) send(v any) {
	c.t.Helper()
	if err := json.NewEncoder(c.conn).Encode(v); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) next() api.Message {
	c.t.Helper()
	if !c.lines.Scan() {
		c.t.Fatalf("连接在 Done 之前断开了：%v", c.lines.Err())
	}
	var m api.Message
	if err := json.Unmarshal(c.lines.Bytes(), &m); err != nil {
		c.t.Fatal(err)
	}
	return m
}

func TestClosingTheConnectionKillsTheScriptAndFreesItsSlot(t *testing.T) {
	addr := startServer(t)
	for range 3 {
		c := start(t, addr, "")
		call := c.next().Call
		if call == nil {
			t.Fatal("脚本没有调用工具")
		}
		pid, err := strconv.Atoi(string(call.Args))
		if err != nil {
			t.Fatal(err)
		}
		_ = c.conn.Close()
		for deadline := time.Now().Add(5 * time.Second); !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("主程序断开 5 秒以后，子进程还在")
			}
		}
	}
}

func TestAChildThatDiesIsReportedInsteadOfLeavingTheCallerWaiting(t *testing.T) {
	c := start(t, startServer(t), "")
	call := c.next().Call
	c.send(api.CallResult{ID: call.ID, Error: "让子进程退出"})
	if done := c.next().Done; done == nil || done.Status != api.Crashed {
		t.Errorf("得到 %+v，应该是 %s", done, api.Crashed)
	}
}

func TestAChildThatWritesAnOverlongLineIsCutOffAtOnce(t *testing.T) {
	c := start(t, startServer(t), overlong)
	if done := c.next().Done; done == nil || done.Status != api.Crashed {
		t.Errorf("得到 %+v，应该是 %s", done, api.Crashed)
	}
}
