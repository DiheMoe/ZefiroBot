package web

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/alertmail"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	mcpapp "github.com/DiheMoe/ZefiroBot/internal/app/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/app/memory"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginkey"
	"github.com/DiheMoe/ZefiroBot/internal/app/render"
	skillapp "github.com/DiheMoe/ZefiroBot/internal/app/skill"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestAnOrdinaryUserIsRefusedByEverySuperUserEndpointBeforeAnyStoreIsRead(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	members := notBannedMembers(logger, "root")
	h := NewHandler(Deps{
		Accounts:   account.New(account.Deps{Accounts: &recordingAccounts{}, Members: members, Logger: logger}),
		Members:    members,
		Agent:      agent.New(agent.Deps{Logger: logger}),
		LLM:        llm.New(llm.Deps{Logger: logger}),
		PluginKeys: pluginkey.New(pluginkey.Deps{Logger: logger}),
		Memory:     memory.New(memory.Deps{Logger: logger}),
		Tasks:      task.New(task.Deps{Logger: logger}),
		MCP:        mcpapp.New(mcpapp.Deps{Logger: logger}),
		Skills:     skillapp.New(skillapp.Deps{}),
		Render:     render.New(render.Deps{}),
		Alerts:     alertmail.New(alertmail.Deps{Logger: logger}),
		Access:     pluginaccess.New(pluginaccess.Deps{Installed: accessrules.NewInstalled([]plugin.Descriptor{agent.Descriptor}, nil)}),
		Logger:     logger,
	})
	tests := []struct{ method, path, body string }{
		{http.MethodGet, "usage", ""},
		{http.MethodGet, "usage/summary?from=2026-12-01&to=2026-12-31", ""},
		{http.MethodGet, "usage/days", ""},
		{http.MethodGet, "usage/months", ""},
		{http.MethodGet, "usage/workspaces?period=today", ""},
		{http.MethodGet, "usage/requesters", ""},
		{http.MethodGet, "budgets", ""},
		{http.MethodPut, "budgets/personal", `{"limit_micro_usd":0}`},
		{http.MethodDelete, "budgets/global", ""},
		{http.MethodGet, "prices", ""},
		{http.MethodPost, "prices/refresh", ""},
		{http.MethodPut, "providers/p/prices/vendor/model", `{"input":"3","output":"15","cache_read":"0.3","cache_write":"3.75","cache_write_1h":"6"}`},
		{http.MethodDelete, "providers/p/prices/vendor/model", ""},
		{http.MethodGet, "providers", ""},
		{http.MethodPost, "providers", `{"name":"p","protocol":"openai","base_url":"https://p.example/v1","api_key":"sk-12345678"}`},
		{http.MethodPut, "providers/p", `{"api_key":"sk-12345678"}`},
		{http.MethodDelete, "providers/p", ""},
		{http.MethodGet, "providers/p/models", ""},
		{http.MethodGet, "model", ""},
		{http.MethodPut, "model", `{"provider":"p","model":"m"}`},
		{http.MethodPut, "model/compaction", `{"provider":"p","model":"m"}`},
		{http.MethodDelete, "model/compaction", ""},
		{http.MethodPut, "model/fallback", `{"provider":"p","model":"m"}`},
		{http.MethodDelete, "model/fallback", ""},
		{http.MethodPut, "model/effort", `{"effort":"high"}`},
		{http.MethodGet, "persona", ""},
		{http.MethodPut, "persona", `{"text":"你是一只猫"}`},
		{http.MethodGet, "context-limits", ""},
		{http.MethodPut, "context-limits", `{"budget_tokens":20000,"keep_tokens":4000}`},
		{http.MethodGet, "tool-keys", ""},
		{http.MethodPut, "tool-keys/web_search", `{"api_key":"tvly-12345678"}`},
		{http.MethodDelete, "tool-keys/web_search", ""},
		{http.MethodGet, "plugin-keys/steam", ""},
		{http.MethodPost, "plugin-keys/steam", `{"api_key":"key-12345678"}`},
		{http.MethodPut, "plugin-keys/steam/1", `{"api_key":"key-12345678"}`},
		{http.MethodDelete, "plugin-keys/steam/1", ""},
		{http.MethodGet, "memory-digest", ""},
		{http.MethodPut, "memory-digest", `{"enabled":false}`},
		{http.MethodGet, "tasks", ""},
		{http.MethodGet, "tasks/1", ""},
		{http.MethodPost, "tasks/1/confirm", ""},
		{http.MethodPost, "tasks/1/cancel", ""},
		{http.MethodPost, "tasks/1/messages", `{"text":"先别动迁移","key":"submission-0001-ab"}`},
		{http.MethodPost, "tasks/1/questions/2/answer", `{"text":"用方案 A"}`},
		{http.MethodGet, "commit-author", ""},
		{http.MethodPut, "commit-author", `{"name":"小明","email":"me@example.com"}`},
		{http.MethodGet, "image-theme", ""},
		{http.MethodPut, "image-theme", `{"template":"card","palette":""}`},
		{http.MethodDelete, "image-theme", ""},
		{http.MethodGet, "alert-mailbox", ""},
		{http.MethodPut, "alert-mailbox", `{"smtp_addr":"smtp.example.com:465","username":"bot@example.com","password":"x","recipients":["me@example.com"]}`},
		{http.MethodDelete, "alert-mailbox", ""},
		{http.MethodPost, "alert-mailbox/test", ""},
		{http.MethodGet, "users?q=abc", ""},
		{http.MethodGet, "users/abc", ""},
		{http.MethodPut, "users/abc/ban", `{"banned":true}`},
		{http.MethodDelete, "users/abc/sessions", ""},
		{http.MethodGet, "users/abc/memories", ""},
		{http.MethodDelete, "users/abc/memories/1", ""},
		{http.MethodGet, "workspaces/group/abc/conversation", ""},
		{http.MethodGet, "global-memories", ""},
		{http.MethodPost, "global-memories", `{"content":"群主叫小明"}`},
		{http.MethodDelete, "global-memories/1", ""},
		{http.MethodPut, "plugins/agent/global", `{"disabled":true}`},
		{http.MethodPut, "plugins/no-such-plugin/global", `{"disabled":true}`},
		{http.MethodGet, "mcp/servers", ""},
		{http.MethodPost, "mcp/servers", `{"name":"notes","description":"笔记","url":"https://mcp.example/notes","headers":[]}`},
		{http.MethodPut, "mcp/servers/notes", `{"description":"笔记","url":"https://mcp.example/notes","headers":null}`},
		{http.MethodPut, "mcp/servers/notes/enabled", `{"enabled":false}`},
		{http.MethodDelete, "mcp/servers/notes", ""},
		{http.MethodGet, "mcp/servers/notes/tools", ""},
		{http.MethodPost, "mcp/servers/notes/refresh", ""},
		{http.MethodGet, "skills", ""},
		{http.MethodGet, "skills/notes", ""},
		{http.MethodPost, "skills", `{"skill_md":"LS0tCm5hbWU6IG5vdGVzCmRlc2NyaXB0aW9uOiDorrDnrJTorrAKLS0tCg==","replaces":""}`},
		{http.MethodPut, "skills/notes/enabled", `{"enabled":true}`},
		{http.MethodDelete, "skills/notes", ""},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			w := httptest.NewRecorder()

			reached := func() (reached any) {
				defer func() { reached = recover() }()
				h.ServeHTTP(w, signedInRequest(tt.method, tt.path, tt.body))
				return nil
			}()

			if reached != nil || w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, store reached: %v, want 403 before any store is read", w.Code, fmt.Sprint(reached))
			}
		})
	}
}
