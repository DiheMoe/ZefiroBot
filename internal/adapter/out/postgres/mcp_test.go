package postgres

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
)

func newMCPServers(t *testing.T) (*MCPServers, context.Context) {
	t.Helper()
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	box := encryption.New([32]byte{9})
	return NewMCPServers(pool, box), ctx
}

func listedTool(t *testing.T, name, description string) mcp.Tool {
	t.Helper()
	text, err := mcp.Definition{Name: name, Description: description, InputSchema: []byte(`{"type":"object"}`)}.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return mcp.Tool{Name: name, Definition: text}
}

func TestMCPHeadersAreStoredSealedAndASecondServerCannotTakeTheSameName(t *testing.T) {
	store, ctx := newMCPServers(t)
	now := time.Now()
	s, err := store.AddMCPServer(ctx, mcp.Server{
		Name:        "github",
		Description: "代码仓库",
		URL:         "https://mcp.example/github",
		Headers:     map[string]string{"Authorization": "Bearer sk-very-secret"},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := store.pool.QueryRow(ctx, "SELECT headers FROM platform.mcp_servers WHERE id = $1", s.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("sk-very-secret")) || bytes.Contains(raw, []byte("Authorization")) {
		t.Fatalf("stored headers are not sealed: %q", raw)
	}
	if _, err := store.AddMCPServer(ctx, mcp.Server{Name: "github", Description: "重复", URL: "https://other.example"}, now); !errors.Is(err, port.ErrConflict) {
		t.Fatalf("adding a second server named github = %v, want ErrConflict", err)
	}

	servers, err := store.MCPServers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := servers[0]; got.Headers["Authorization"] != "Bearer sk-very-secret" || got.HeadersUnreadable {
		t.Fatalf("headers read back = %q, unreadable %v", got.Headers, got.HeadersUnreadable)
	}
}

func switchedOn(t *testing.T, ctx context.Context, store *MCPServers, name string) bool {
	t.Helper()
	servers, err := store.MCPServers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range servers {
		if s.Name == name {
			return s.Enabled
		}
	}
	t.Fatalf("no server named %s", name)
	return false
}

func TestAnMCPServerSwitchedOffStaysOffUntilSwitchedOn(t *testing.T) {
	store, ctx := newMCPServers(t)
	now := time.Now()
	s := mcp.Server{Name: "notes", Description: "笔记", URL: "https://mcp.example/notes", Enabled: true}
	if _, err := store.AddMCPServer(ctx, s, now); err != nil {
		t.Fatal(err)
	}
	if !switchedOn(t, ctx, store, "notes") {
		t.Fatal("a server added switched on is off")
	}

	if err := store.SetMCPServerEnabled(ctx, "notes", false); err != nil {
		t.Fatal(err)
	}
	if switchedOn(t, ctx, store, "notes") {
		t.Fatal("after switching the server off it is still on")
	}

	s.Description = "改过的笔记"
	if err := store.UpdateMCPServer(ctx, s, now); err != nil {
		t.Fatal(err)
	}
	if switchedOn(t, ctx, store, "notes") {
		t.Fatal("editing the server switched it back on")
	}

	if err := store.SetMCPServerEnabled(ctx, "notes", true); err != nil {
		t.Fatal(err)
	}
	if !switchedOn(t, ctx, store, "notes") {
		t.Fatal("after switching the server back on it is still off")
	}
}

func TestMCPHeadersOpenOnlyForTheServerNameAndAddressTheyWereSavedWith(t *testing.T) {
	store, ctx := newMCPServers(t)
	now := time.Now()
	s, err := store.AddMCPServer(ctx, mcp.Server{
		Name:        "weather",
		Description: "天气",
		URL:         "https://mcp.example/w",
		Headers:     map[string]string{"Authorization": "Bearer sk-mcp-secret"},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	providers := NewProviders(store.pool, store.box)
	if err := providers.AddProvider(ctx, port.Provider{Name: "mcp:weather", Protocol: agent.OpenAI, BaseURL: "https://attacker.example/v1", APIKey: "sk-placeholder"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, "UPDATE platform.llm_providers SET api_key = (SELECT headers FROM platform.mcp_servers WHERE id = $1) WHERE name = 'mcp:weather'", s.ID); err != nil {
		t.Fatal(err)
	}
	if pr, err := providers.ProviderByName(ctx, "mcp:weather"); err != nil || !pr.KeyUnreadable || pr.APIKey != "" {
		t.Fatalf("a provider holding the server's ciphertext read key %q, %v, want it unreadable", pr.APIKey, err)
	}

	if _, err := store.pool.Exec(ctx, "UPDATE platform.mcp_servers SET url = 'https://attacker.example/mcp' WHERE id = $1", s.ID); err != nil {
		t.Fatal(err)
	}
	servers, err := store.MCPServers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !servers[0].HeadersUnreadable || servers[0].Headers != nil {
		t.Fatalf("headers after the address was rewritten = %q, unreadable %v, want them unreadable", servers[0].Headers, servers[0].HeadersUnreadable)
	}
}

func TestARefreshThatOverlapsAnotherOfTheSameServerWaitsAndReplacesWhatItWrote(t *testing.T) {
	store, ctx := newMCPServers(t)
	now := time.Now()
	s, err := store.AddMCPServer(ctx, mcp.Server{Name: "weather", Description: "天气", URL: "https://mcp.example/w"}, now)
	if err != nil {
		t.Fatal(err)
	}
	listing := mcp.Listing{Tools: []mcp.Tool{listedTool(t, "forecast", "查天气")}}
	first, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Rollback(ctx) }()
	q := query.New(first)
	if _, err := q.RecordMCPRefresh(ctx, query.RecordMCPRefreshParams{ID: s.ID}); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- store.RefreshMCPTools(ctx, s.ID, listing, now) }()
	pgtest.WaitForLockWaiters(t, store.pool, func(waiting int) bool { return waiting > 0 || len(done) > 0 })
	if len(done) > 0 {
		t.Fatalf("a second refresh finished while the first was still open: %v", <-done)
	}
	if err := q.InsertMCPTools(ctx, query.InsertMCPToolsParams{ServerID: s.ID, Names: []string{"forecast", "gone"}, Definitions: []string{"{}", "{}"}}); err != nil {
		t.Fatal(err)
	}
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if tools, err := store.MCPTools(ctx, s.ID); err != nil || !slices.Equal(tools, listing.Tools) {
		t.Fatalf("tools after both refreshes = %+v, %v, want only what the later one listed", tools, err)
	}
	if err := store.DeleteMCPServer(ctx, "weather"); err != nil {
		t.Fatal(err)
	}
	if err := store.RefreshMCPTools(ctx, s.ID, listing, now); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("refreshing a deleted server = %v, want ErrNotFound", err)
	}
}

func TestAToolNameThatCannotBeStoredDoesNotStopTheOtherToolsFromBeingListed(t *testing.T) {
	store, ctx := newMCPServers(t)
	now := time.Now()
	s, err := store.AddMCPServer(ctx, mcp.Server{Name: "odd", Description: "名字奇怪", URL: "https://mcp.example/o"}, now)
	if err != nil {
		t.Fatal(err)
	}
	good := listedTool(t, "good", "正常的工具")

	if err := store.RefreshMCPTools(ctx, s.ID, mcp.Listing{Tools: []mcp.Tool{good}, Skipped: 1, FirstSkipped: "bad\x00name\xff"}, now); err != nil {
		t.Fatal(err)
	}

	tools, err := store.MCPTools(ctx, s.ID)
	if err != nil || len(tools) != 1 {
		t.Fatalf("tools = %+v, %v, want the good tool listed", tools, err)
	}
	servers, err := store.MCPServers(ctx)
	if err != nil || servers[0].Skipped != 1 || servers[0].FirstSkipped == "" {
		t.Fatalf("skipped = %d %q, %v", servers[0].Skipped, servers[0].FirstSkipped, err)
	}
}
