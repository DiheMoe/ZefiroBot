package llm

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var superUser = plugin.Actor{ID: "super-openid", Role: plugin.RoleMember, SuperUser: true}

func asSuperUser[T any](t *testing.T, gate func(plugin.Actor) (T, error)) T {
	t.Helper()
	su, err := gate(superUser)
	if err != nil {
		t.Fatal(err)
	}
	return su
}

type priceKey struct {
	providerID int64
	model      string
}

type catalogKey struct {
	protocol agentrules.Protocol
	model    string
}

// 嵌入别名而不是 port.Providers，否则嵌入的字段叫 Providers，和同名的方法冲突。
type providersPort = port.Providers

type fakeStore struct {
	providersPort
	port.Prices
	port.UsageLog
	mu         sync.Mutex
	settings   port.Settings
	providers  []port.Provider
	prices     map[priceKey]agentrules.Rates
	pricesHang bool
	catalog    map[catalogKey]port.CatalogModel
	catalogAt  time.Time
	remoteErr  error
	fetches    int
	usage      []port.UsageRecord
	claims     map[string]time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		settings:  port.Settings{Main: port.ModelSetting{ProviderID: 1, Model: "model"}},
		providers: []port.Provider{{ID: 1, Name: "p", Protocol: agentrules.Anthropic, BaseURL: "https://p.example", APIKey: "key-12345678"}},
		prices:    map[priceKey]agentrules.Rates{},
		catalog:   map[catalogKey]port.CatalogModel{},
		claims:    map[string]time.Time{},
	}
}

func (m *fakeStore) ManualPrice(ctx context.Context, providerID int64, model string) (agentrules.Rates, error) {
	m.mu.Lock()
	r, ok := m.prices[priceKey{providerID, model}]
	hang := m.pricesHang
	m.mu.Unlock()
	if hang {
		<-ctx.Done()
		return agentrules.Rates{}, ctx.Err()
	}
	if !ok {
		return agentrules.Rates{}, port.ErrNotFound
	}
	return r, nil
}

func (m *fakeStore) CatalogModel(_ context.Context, protocol agentrules.Protocol, model string) (port.CatalogModel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.catalog[catalogKey{protocol, model}]
	if !ok {
		return port.CatalogModel{}, port.ErrNotFound
	}
	return c, nil
}

func (m *fakeStore) CatalogFetchedAt(context.Context) (time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.catalogAt.IsZero() {
		return time.Time{}, port.ErrNotFound
	}
	return m.catalogAt, nil
}

func (m *fakeStore) ReplaceCatalog(_ context.Context, models []port.CatalogModel, fetchedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.catalog = map[catalogKey]port.CatalogModel{}
	for _, c := range models {
		m.catalog[catalogKey{c.Protocol, c.Model}] = c
	}
	m.catalogAt = fetchedAt
	return nil
}

func (m *fakeStore) FetchCatalog(context.Context) ([]port.CatalogModel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fetches++
	return nil, m.remoteErr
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

func (m *fakeStore) RecordUsage(ctx context.Context, r port.UsageRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.usage = append(m.usage, r)
	return nil
}

func (m *fakeStore) SumUsage(_ context.Context, since, until time.Time) (agentrules.UsageSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var sum agentrules.UsageSummary
	costs := map[string]agentrules.MicroUSD{}
	for _, r := range m.usage {
		if r.Priced && !r.StartedAt.Before(since) && r.StartedAt.Before(until) {
			sum.Cost += r.Cost
			costs[r.RequesterID] += r.Cost
		}
	}
	for id, cost := range costs {
		sum.Requesters = append(sum.Requesters, agentrules.RequesterSpend{RequesterID: id, Spend: agentrules.Spend{Cost: cost}})
	}
	slices.SortFunc(sum.Requesters, func(a, b agentrules.RequesterSpend) int { return cmp.Compare(b.Cost, a.Cost) })
	return sum, nil
}

func (m *fakeStore) Spent(ctx context.Context, since time.Time) (agentrules.MicroUSD, error) {
	sum, err := m.SumUsage(ctx, since, since.AddDate(100, 0, 0))
	return sum.Cost, err
}

func (m *fakeStore) Claim(_ context.Context, key string, expires time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if until, ok := m.claims[key]; ok && time.Now().Before(until) {
		return false, nil
	}
	m.claims[key] = expires
	return true, nil
}

type fakeLLM struct{ port.LLM }

func newService(m *fakeStore, llm *fakeLLM) *Service {
	return New(testDeps(m, llm))
}

func testDeps(m *fakeStore, llm *fakeLLM) Deps {
	return Deps{
		Providers:     m,
		Prices:        m,
		Catalog:       m,
		CatalogSource: m,
		Settings:      m,
		Usage:         m,
		NoticeClaims:  m,
		LLMs:          map[agentrules.Protocol]port.LLM{agentrules.Anthropic: llm},
		SuperUsers:    []string{superUser.ID},
		Logger:        slog.New(slog.DiscardHandler),
	}
}
