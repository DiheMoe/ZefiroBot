package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
)

type fakes struct {
	port.MCPStore
	mu      sync.Mutex
	servers []rules.Server
	list    func(ctx context.Context, url string) ([]rules.Definition, error)
	lists   int
}

func newFakes(servers ...rules.Server) *fakes {
	return &fakes{servers: servers}
}

func (f *fakes) MCPServers(context.Context) ([]rules.Server, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.servers), nil
}

func (f *fakes) RefreshMCPTools(context.Context, int64, rules.Listing, time.Time) error {
	return nil
}

func (f *fakes) RecordMCPRefreshFailure(context.Context, int64, string, time.Time) error { return nil }

func (f *fakes) ListTools(ctx context.Context, srv rules.Server) ([]rules.Definition, []string, error) {
	f.mu.Lock()
	f.lists++
	list := f.list
	f.mu.Unlock()
	tools, err := list(ctx, srv.URL)
	return tools, nil, err
}

func (f *fakes) CallTool(context.Context, rules.Server, rules.Definition, json.RawMessage) (port.MCPToolResult, error) {
	return port.MCPToolResult{}, errors.New("not used")
}

func newService(f *fakes, logger *slog.Logger) *Service {
	return New(Deps{
		Store:     f,
		Client:    f,
		Installed: accessrules.NewInstalled(nil, nil),
		Logger:    logger,
	})
}

var forecast = rules.Definition{Name: "forecast", Description: "查天气", InputSchema: json.RawMessage(`{"type":"object"}`)}

func TestRequestHeadersAndTheURLPathAndQueryStayOutOfTheLogs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakes(rules.Server{
			ID:          1,
			Name:        "weather",
			Description: "查天气",
			URL:         "https://mcp.example/key-in-path?token=key-in-query",
			Headers:     map[string]string{"Authorization": "Bearer header-secret"},
		})
		var logs bytes.Buffer
		s := newService(f, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))

		f.list = func(context.Context, string) ([]rules.Definition, error) {
			return []rules.Definition{forecast, {Name: "bad name", InputSchema: json.RawMessage(`{}`)}}, nil
		}
		_ = s.RefreshAll(t.Context())
		f.list = func(context.Context, string) ([]rules.Definition, error) {
			return nil, errors.New("MCP 服务返回状态码 401")
		}
		_ = s.RefreshAll(t.Context())

		out := logs.String()
		for _, want := range []string{"跳过名字或者定义不合规范的 MCP 工具", "刷新 MCP 服务的工具失败", "mcp.example"} {
			if !strings.Contains(out, want) {
				t.Fatalf("logs miss %q:\n%s", want, out)
			}
		}
		for _, secret := range []string{"header-secret", "key-in-path", "key-in-query"} {
			if strings.Contains(out, secret) {
				t.Fatalf("logs contain %q:\n%s", secret, out)
			}
		}
	})
}
