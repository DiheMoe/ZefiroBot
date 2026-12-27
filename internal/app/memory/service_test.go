package memory

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var (
	group     = plugin.Workspace{Kind: plugin.Group, ID: "g"}
	member    = plugin.Actor{ID: "member-openid", Role: plugin.RoleMember}
	superUser = plugin.Actor{ID: "super-openid", Role: plugin.RoleMember, SuperUser: true}
	admin     = plugin.Actor{ID: "admin-openid", Role: plugin.RoleAdmin}
	bystander = plugin.Actor{ID: "bystander-openid", Role: plugin.RoleMember}
)

func asSuperUser[T any](t *testing.T, gate func(plugin.Actor) (T, error)) T {
	t.Helper()
	su, err := gate(superUser)
	if err != nil {
		t.Fatal(err)
	}
	return su
}

type fakeStore struct {
	port.Memories
	mu           sync.Mutex
	settings     port.Settings
	entries      map[plugin.Workspace][]agentrules.Entry
	memories     []agentrules.Memory
	lastMemoryID int64
	optedOut     map[string]bool
	floors       map[floorKey]time.Time
	digests      []digestRow
	lastDigestID int64
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		settings: port.Settings{Main: port.ModelSetting{ProviderID: 1, Model: "model"}},
		entries:  map[plugin.Workspace][]agentrules.Entry{},
		optedOut: map[string]bool{},
		floors:   map[floorKey]time.Time{},
	}
}

func (m *fakeStore) Settings(context.Context) (port.Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings, nil
}

func (m *fakeStore) UpdateSettings(_ context.Context, change func(*port.Settings) error) (port.Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.settings
	if err := change(&s); err != nil {
		return port.Settings{}, err
	}
	m.settings = s
	return s, nil
}

// 嵌入别名而不是 port.Providers，否则嵌入的字段叫 Providers，挡住了同名的方法。
type providersPort = port.Providers

type models struct {
	providersPort
	port.Prices
	port.Catalog
	port.UsageLog
}

func (models) Provider(context.Context, int64) (port.Provider, error) {
	return port.Provider{ID: 1, Name: "p", Protocol: agentrules.Anthropic, BaseURL: "https://p.example", APIKey: "key-12345678"}, nil
}

func (models) ManualPrice(context.Context, int64, string) (agentrules.Rates, error) {
	return agentrules.Rates{}, port.ErrNotFound
}

func (models) CatalogModel(context.Context, agentrules.Protocol, string) (port.CatalogModel, error) {
	return port.CatalogModel{}, port.ErrNotFound
}

func (models) RecordUsage(context.Context, port.UsageRecord) error {
	return nil
}

type fakeLLM struct {
	port.LLM
	mu       sync.Mutex
	requests []port.LLMRequest
	respond  func(req port.LLMRequest) (port.LLMResponse, error)
}

func (f *fakeLLM) Complete(_ context.Context, req port.LLMRequest) (port.LLMResponse, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	return f.respond(req)
}

func answer(text string) port.LLMResponse {
	return port.LLMResponse{Raw: []byte(`[]`), Text: text, StopReason: agentrules.StopEnd}
}

func lastUser(req port.LLMRequest) string {
	var texts []string
	for _, p := range req.Messages[len(req.Messages)-1].User {
		texts = append(texts, p.Text)
	}
	return strings.Join(texts, "\n")
}

func newService(m *fakeStore, f *fakeLLM) *Service {
	logger := slog.New(slog.DiscardHandler)
	return New(Deps{
		Memories:     m,
		Digests:      m,
		Conversation: m,
		Settings:     m,
		LLM: llm.New(llm.Deps{
			Providers:  models{},
			Prices:     models{},
			Catalog:    models{},
			Usage:      models{},
			LLMs:       map[agentrules.Protocol]port.LLM{agentrules.Anthropic: f},
			SuperUsers: []string{superUser.ID},
			Logger:     logger,
		}),
		Logger: logger,
	})
}

func remember(t *testing.T, m *fakeStore, mem agentrules.Memory) int64 {
	t.Helper()
	mem.CreatedAt = time.Now()
	if mem.AuthorID == "" {
		mem.AuthorID = mem.Subject
	}
	id, err := m.SaveMemory(t.Context(), mem, 0, func([]agentrules.Memory, bool) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return id
}
