package web

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accountrules "github.com/DiheMoe/ZefiroBot/internal/domain/account"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

type stallingAccounts struct {
	port.WebAccounts
}

func (stallingAccounts) WebSessionByToken(ctx context.Context, _ []byte, _ time.Time) (accountrules.Session, error) {
	if err := ctx.Err(); err != nil {
		return accountrules.Session{}, err
	}
	return accountrules.Session{ID: 1, OpenID: "u", LastUsedAt: time.Now()}, nil
}

func (stallingAccounts) DeleteWebSession(ctx context.Context, _ string, _ int64) error {
	<-ctx.Done()
	return ctx.Err()
}

func (stallingAccounts) WebSessions(ctx context.Context, _ string, _ time.Time) ([]accountrules.Session, error) {
	return nil, ctx.Err()
}

// 气泡里有 goroutine 卡在真实的 socket 上时，synctest 的时间不走，所以连接用 net.Pipe，不用 httptest.NewServer 的回环连接。
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return &net.UnixAddr{Name: "pipe", Net: "pipe"}
}

func (l *pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	server, client := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestAWriteWithoutABodyThatRunsOutOfTimeDoesNotBreakLaterRequestsOnItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger := slog.New(slog.DiscardHandler)
		listener := newPipeListener()
		server := &http.Server{Handler: NewHandler(Deps{
			Accounts: account.New(account.Deps{Accounts: stallingAccounts{}, Members: notBannedMembers(logger), Logger: logger}),
			Logger:   logger,
		})}
		go func() { _ = server.Serve(listener) }()
		client := &http.Client{Transport: &http.Transport{DialContext: listener.dial}}
		defer func() { _ = server.Close() }()
		defer client.CloseIdleConnections()
		send := func(method, path string) (int, bool) {
			var reused bool
			trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }}
			r, err := http.NewRequestWithContext(httptrace.WithClientTrace(t.Context(), trace), method, "http://zefiro.test"+PathPrefix+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Content-Type", "application/json")
			r.AddCookie(&http.Cookie{Name: api.SessionCookie, Value: sessionToken})
			resp, err := client.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			return resp.StatusCode, reused
		}

		if status, _ := send(http.MethodDelete, "session"); status != http.StatusInternalServerError {
			t.Fatalf("a logout the store never answers = %d, want 500 when the request runs out of time", status)
		}
		for range 2 {
			if status, reused := send(http.MethodGet, "sessions"); status != http.StatusOK || !reused {
				t.Fatalf("a later request = %d on a reused connection %v, want 200 on the same connection", status, reused)
			}
		}
	})
}

func TestARefusedRequestWhoseBodyNeverArrivesDoesNotHoldItsConnection(t *testing.T) {
	for name, head := range map[string]string{
		"not JSON":        "POST " + PathPrefix + "session HTTP/1.1\r\nContent-Type: text/plain\r\n",
		"unknown path":    "POST " + PathPrefix + "nope HTTP/1.1\r\nContent-Type: application/json\r\n",
		"GET with a body": "GET " + PathPrefix + "nope HTTP/1.1\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				listener := newPipeListener()
				server := &http.Server{Handler: NewHandler(Deps{Logger: slog.New(slog.DiscardHandler)})}
				go func() { _ = server.Serve(listener) }()
				defer func() { _ = server.Close() }()
				conn, err := listener.dial(t.Context(), "", "")
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = conn.Close() }()
				start := time.Now()
				_ = conn.SetDeadline(start.Add(time.Hour))
				_, _ = io.WriteString(conn, head+"Host: zefiro.test\r\nContent-Length: 100\r\n\r\n")
				_, err = io.Copy(io.Discard, conn)
				if held := time.Since(start); err != nil || held > time.Minute {
					t.Fatalf("the connection was held for %s (%v), want it closed within a minute", held, err)
				}
			})
		})
	}
}
