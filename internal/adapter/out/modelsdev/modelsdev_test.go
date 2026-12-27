package modelsdev

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

const fixture = `{
  "anthropic": {"id": "anthropic", "name": "Anthropic", "models": {
    "claude-a": {"id": "claude-a", "cost": {"input": 3, "output": 15, "cache_read": 0.3, "cache_write": 3.75}},
    "claude-tiered": {"id": "claude-tiered", "cost": {"input": 0.1, "output": 0.5, "cache_read": 0.01, "cache_write": 0.125,
      "tiers": [{"input": 0.5, "output": 2.5, "cache_read": 0.05, "cache_write": 0.625, "tier": {"type": "context", "size": 100000}}]}},
    "claude-no-cost": {"id": "claude-no-cost"},
    "claude-too-precise": {"id": "claude-too-precise", "cost": {"input": 0.0000001, "output": 1}},
    "claude-unknown-tier": {"id": "claude-unknown-tier", "cost": {"input": 1, "output": 2,
      "tiers": [{"input": 2, "output": 4, "tier": {"type": "time", "size": 18}}]}},
    "claude-reasoning-priced": {"id": "claude-reasoning-priced", "cost": {"input": 1, "output": 5, "reasoning": 10}}
  }},
  "openai": {"id": "openai", "models": {
    "gpt-x": {"id": "gpt-x", "cost": {"input": 2, "output": 10, "cache_read": 0.1,
      "tiers": [{"input": 4, "output": 15, "cache_read": 0.2, "cache_write": 5, "tier": {"type": "context", "size": 272000}}],
      "context_over_200k": {"input": 4, "output": 15, "cache_read": 0.2, "cache_write": 5}}},
    "gpt-reasoning-as-output": {"id": "gpt-reasoning-as-output", "cost": {"input": 1, "output": 8, "reasoning": 8.0}}
  }},
  "google": {"id": "google", "models": {
    "gemini-y": {"id": "gemini-y", "cost": {"input": 1.25, "output": 10, "input_audio": 3}},
    "gemini-cache-only": {"id": "gemini-cache-only", "cost": {"cache_read": 0.1}}
  }},
  "relay": {"id": "relay", "models": {
    "claude-a": {"id": "claude-a", "cost": {"input": 9, "output": 99}},
    "relay-only": {"id": "relay-only", "cost": {"input": 1, "output": 1}}
  }}
}`

func serve(t *testing.T, body string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/api.json", "test", slog.New(slog.DiscardHandler))
}

func TestCatalogKeepsTheThreeProvidersUsablePricesWithMissingOnesAsZeroAndDerivedOneHourWrites(t *testing.T) {
	prices, err := serve(t, fixture).FetchCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]agent.Price{}
	for _, p := range prices {
		got[string(p.Protocol)+"/"+p.Model] = p.Price
	}
	want := map[string]agent.Price{
		"anthropic/claude-a": {Rates: agent.Rates{Input: 3_000_000, Output: 15_000_000, CacheRead: 300_000, CacheWrite: 3_750_000, CacheWrite1h: 6_000_000}},
		"anthropic/claude-tiered": {
			Rates: agent.Rates{Input: 100_000, Output: 500_000, CacheRead: 10_000, CacheWrite: 125_000, CacheWrite1h: 200_000},
			Tiers: []agent.Tier{{Above: 100_000, Rates: agent.Rates{Input: 500_000, Output: 2_500_000, CacheRead: 50_000, CacheWrite: 625_000, CacheWrite1h: 1_000_000}}},
		},
		"openai/gpt-x": {
			Rates: agent.Rates{Input: 2_000_000, Output: 10_000_000, CacheRead: 100_000},
			Tiers: []agent.Tier{{Above: 272_000, Rates: agent.Rates{Input: 4_000_000, Output: 15_000_000, CacheRead: 200_000, CacheWrite: 5_000_000}}},
		},
		"openai/gpt-reasoning-as-output": {Rates: agent.Rates{Input: 1_000_000, Output: 8_000_000}},
		"google/gemini-y":                {Rates: agent.Rates{Input: 1_250_000, Output: 10_000_000}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("prices =\n%+v\nwant\n%+v", got, want)
	}
}

func TestCatalogTakesTheInputLimitAsTheContextWindowAndReadsWhetherImagesAreAccepted(t *testing.T) {
	body := `{"openai": {"models": {
    "both-limits": {"cost": {"input": 1, "output": 2}, "limit": {"context": 400000, "input": 272000, "output": 128000}, "modalities": {"input": ["text", "image"]}},
    "context-only": {"cost": {"input": 1, "output": 2}, "limit": {"context": 128000, "output": 16384}, "modalities": {"input": ["text"]}},
    "no-limits": {"cost": {"input": 1, "output": 2}},
    "malformed": {"cost": {"input": 1, "output": 2}, "limit": {"context": "big"}, "modalities": {"input": "image"}}
  }}}`

	models, err := serve(t, body).FetchCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	type limits struct {
		window int64
		images agent.ImageInput
	}
	got := map[string]limits{}
	for _, m := range models {
		got[m.Model] = limits{m.ContextWindow, m.ImageInput}
	}
	want := map[string]limits{
		"both-limits":  {272000, agent.ImagesSupported},
		"context-only": {128000, agent.ImagesUnsupported},
		"no-limits":    {0, agent.ImagesUnknown},
		"malformed":    {0, agent.ImagesUnknown},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("limits = %+v, want %+v", got, want)
	}
}
