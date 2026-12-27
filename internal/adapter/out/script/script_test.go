package script

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	api "github.com/DiheMoe/ZefiroBot/protocol/script"
)

func serve(t *testing.T, handle func(lines *bufio.Scanner, send func(api.Message))) *Client {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		lines := bufio.NewScanner(conn)
		lines.Buffer(nil, api.MaxLine)
		lines.Scan()
		handle(lines, func(m api.Message) { _ = json.NewEncoder(conn).Encode(m) })
	}()
	return New(ln.Addr().String())
}

func noCalls(context.Context, string, json.RawMessage) (json.RawMessage, string) { return nil, "" }

func TestAConnectionThatClosesWithoutAResultIsACrashNotAnEmptyOutput(t *testing.T) {
	c := serve(t, func(*bufio.Scanner, func(api.Message)) {})
	if got, err := c.Run(t.Context(), "print(1)", nil, noCalls); !errors.Is(err, port.ErrScriptCrashed) {
		t.Fatalf("Run = %+v, %v, want ErrScriptCrashed", got, err)
	}
}

func TestEndingTheContextDisconnectsAtOnceSoThatTheServiceKillsTheScript(t *testing.T) {
	disconnected := make(chan struct{})
	c := serve(t, func(lines *bufio.Scanner, send func(api.Message)) {
		send(api.Message{Call: &api.Call{ID: 1, Name: "clock", Args: json.RawMessage(`{}`)}})
		for lines.Scan() {
		}
		close(disconnected)
	})
	ctx, cancel := context.WithCancel(t.Context())
	_, err := c.Run(ctx, "await clock()", nil, func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, string) {
		cancel()
		<-ctx.Done()
		return nil, "停了"
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}
	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("still connected 5 seconds after the context ended")
	}
}

func TestACallStillRunningWhenTheScriptEndsIsFinishedBecauseItMayHaveCostMoney(t *testing.T) {
	started := make(chan struct{})
	c := serve(t, func(_ *bufio.Scanner, send func(api.Message)) {
		send(api.Message{Call: &api.Call{ID: 1, Name: "web_search", Args: json.RawMessage(`{}`)}})
		<-started
		send(api.Message{Done: &api.Done{Status: api.Failed, Error: "另一个调用失败了"}})
	})
	finished := false
	_, err := c.Run(t.Context(), "", nil, func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, string) {
		close(started)
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
			finished = true
		}
		return nil, ""
	})
	if err != nil || !finished {
		t.Fatalf("Run = %v with the call finished: %v, want it to run to its end", err, finished)
	}
}

func TestTheLargestResultFitsInOneLineEvenWhenItIsFullOfAngleBrackets(t *testing.T) {
	c := serve(t, func(lines *bufio.Scanner, send func(api.Message)) {
		send(api.Message{Call: &api.Call{ID: 1, Name: "web_fetch", Args: json.RawMessage(`{}`)}})
		if lines.Scan() {
			send(api.Message{Done: &api.Done{Status: api.Finished, Output: "收到了"}})
		}
	})
	data := json.RawMessage(`"` + strings.Repeat("<", agentrules.ScriptDataLimit-2) + `"`)
	got, err := c.Run(t.Context(), "await web_fetch()", nil, func(context.Context, string, json.RawMessage) (json.RawMessage, string) { return data, "" })
	if err != nil || got.Output != "收到了" {
		t.Fatalf("Run = %+v, %v, want the script to receive the result", got, err)
	}
}
