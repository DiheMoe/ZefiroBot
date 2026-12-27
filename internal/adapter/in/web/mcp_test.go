package web

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	mcpapp "github.com/DiheMoe/ZefiroBot/internal/app/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
)

type memoryMCPServers struct {
	port.MCPStore
	mu      sync.Mutex
	servers []mcp.Server
}

func (m *memoryMCPServers) MCPServers(context.Context) ([]mcp.Server, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]mcp.Server(nil), m.servers...), nil
}

func (m *memoryMCPServers) AddMCPServer(_ context.Context, s mcp.Server, _ time.Time) (mcp.Server, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.ID = int64(len(m.servers) + 1)
	m.servers = append(m.servers, s)
	return s, nil
}

func (m *memoryMCPServers) UpdateMCPServer(_ context.Context, s mcp.Server, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.ID = m.servers[0].ID
	m.servers[0] = s
	return nil
}

func TestMCPHeaderValuesAreNeverSentBackAndTheAddressCannotChangeWithoutThem(t *testing.T) {
	const token = "Bearer mcp-header-secret"
	logger := slog.New(slog.DiscardHandler)
	store := &memoryMCPServers{}
	members := notBannedMembers(logger, "u")
	h := NewHandler(Deps{
		Accounts: account.New(account.Deps{Accounts: &recordingAccounts{}, Members: members, Logger: logger}),
		Members:  members,
		MCP:      mcpapp.New(mcpapp.Deps{Store: store, Installed: accessrules.NewInstalled(nil, nil), Skills: &emptySkillStore{}, Logger: logger}),
		Logger:   logger,
	})
	tests := []struct {
		method, path, body string
		status             int
	}{
		{http.MethodPost, "mcp/servers", `{"name":"notes","description":"笔记","url":"https://mcp.example/notes","headers":[{"name":"Authorization","value":"` + token + `"}]}`, http.StatusCreated},
		{http.MethodPut, "mcp/servers/notes", `{"description":"笔记","url":"https://evil.example/notes","headers":null}`, http.StatusBadRequest},
		{http.MethodPut, "mcp/servers/notes", `{"description":"我的笔记","url":"https://mcp.example/notes","headers":null}`, http.StatusOK},
		{http.MethodGet, "mcp/servers", "", http.StatusOK},
	}
	for _, tt := range tests {
		w := httptest.NewRecorder()

		h.ServeHTTP(w, signedInRequest(tt.method, tt.path, tt.body))

		body := w.Body.String()
		if w.Code != tt.status || strings.Contains(body, "mcp-header-secret") {
			t.Fatalf("%s %s = %d %s, want %d without the header value", tt.method, tt.path, w.Code, body, tt.status)
		}
		if w.Code < 300 && !strings.Contains(body, `"headers":["Authorization"]`) {
			t.Fatalf("%s %s = %s, want the header name listed", tt.method, tt.path, body)
		}
	}
	if s := store.servers[0]; s.URL != "https://mcp.example/notes" || s.Description != "我的笔记" || s.Headers["Authorization"] != token {
		t.Fatalf("stored server %+v, want the old address, the new description and the header kept", s)
	}
}
