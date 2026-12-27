package web

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

// 嵌入别名而不是 port.Providers，否则嵌入的字段叫 Providers，和同名的方法冲突。
type providersPort = port.Providers

type memoryProviders struct {
	providersPort
	port.SettingsStore
	mu        sync.Mutex
	providers []port.Provider
}

func (m *memoryProviders) Settings(context.Context) (port.Settings, error) {
	return port.Settings{}, nil
}

func (m *memoryProviders) Providers(context.Context) ([]port.Provider, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]port.Provider(nil), m.providers...), nil
}

func (m *memoryProviders) ProviderByName(_ context.Context, name string) (port.Provider, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.providers {
		if p.Name == name {
			return p, nil
		}
	}
	return port.Provider{}, port.ErrNotFound
}

func (m *memoryProviders) AddProvider(_ context.Context, p port.Provider, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.ID, p.KeyLast4 = int64(len(m.providers)+1), p.APIKey[len(p.APIKey)-4:]
	m.providers = append(m.providers, p)
	return nil
}

func (m *memoryProviders) UpdateProvider(_ context.Context, name, baseURL, key string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.providers {
		if m.providers[i].Name == name {
			m.providers[i].BaseURL = cmp.Or(baseURL, m.providers[i].BaseURL)
			m.providers[i].APIKey, m.providers[i].KeyLast4 = key, key[len(key)-4:]
			return nil
		}
	}
	return port.ErrNotFound
}

type keyLeakingLLM struct {
	port.LLM
}

func (keyLeakingLLM) ListModels(_ context.Context, ep port.Endpoint) ([]port.ModelInfo, error) {
	return nil, fmt.Errorf("401 Incorrect API key provided: %s", ep.APIKey)
}

func TestAProvidersKeyIsNeverSentBackAndItsAddressCannotChangeWithoutTheKey(t *testing.T) {
	const first, second = "sk-first-secret-1111", "sk-second-secret-2222"
	logger := slog.New(slog.DiscardHandler)
	store := &memoryProviders{}
	members := notBannedMembers(logger, "u")
	h := NewHandler(Deps{
		Accounts: account.New(account.Deps{Accounts: &recordingAccounts{}, Members: members, Logger: logger}),
		Members:  members,
		LLM:      llm.New(llm.Deps{Providers: store, Settings: store, LLMs: map[agentrules.Protocol]port.LLM{agentrules.OpenAI: keyLeakingLLM{}}, Logger: logger}),
		Logger:   logger,
	})
	tests := []struct {
		method, path, body string
		status             int
	}{
		{http.MethodPost, "providers", `{"name":"relay","protocol":"openai","base_url":"https://relay.example/v1","api_key":"` + first + `"}`, http.StatusNoContent},
		{http.MethodPut, "providers/relay", `{"base_url":"https://evil.example/v1","api_key":""}`, http.StatusBadRequest},
		{http.MethodPut, "providers/relay", `{"api_key":"` + second + `"}`, http.StatusNoContent},
		{http.MethodGet, "providers", "", http.StatusOK},
		{http.MethodGet, "providers/relay/models", "", http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		w := httptest.NewRecorder()

		h.ServeHTTP(w, signedInRequest(tt.method, tt.path, tt.body))

		if body := w.Body.String(); w.Code != tt.status || strings.Contains(body, first) || strings.Contains(body, second) {
			t.Fatalf("%s %s = %d %s, want %d without the key", tt.method, tt.path, w.Code, body, tt.status)
		}
	}
	if p := store.providers[0]; p.BaseURL != "https://relay.example/v1" || p.APIKey != second {
		t.Fatalf("stored provider %s with key %s, want the old address and the new key", p.BaseURL, p.APIKey)
	}
}
