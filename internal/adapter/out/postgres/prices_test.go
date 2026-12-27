package postgres

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

func TestCatalogStartsEmptyAndEachReplacementDropsModelsThatAreGoneAndKeepsTheTiersAndLimits(t *testing.T) {
	ctx := context.Background()
	store := NewModelCatalog(newPlatformDatabase(t))
	first := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	second := first.Add(24 * time.Hour)
	tiered := agent.Price{
		Rates: agent.Rates{Input: 100_000, Output: 500_000, CacheRead: 10_000, CacheWrite: 125_000, CacheWrite1h: 200_000},
		Tiers: []agent.Tier{{Above: 100_000, Rates: agent.Rates{Input: 500_000, Output: 2_500_000, CacheRead: 50_000, CacheWrite: 625_000, CacheWrite1h: 1_000_000}}},
	}
	flat := agent.Price{Rates: agent.Rates{Input: 3_000_000, Output: 15_000_000}}
	kept := port.CatalogModel{Protocol: agent.Anthropic, Model: "kept", Price: tiered, ContextWindow: 200_000, ImageInput: agent.ImagesSupported}
	textOnly := port.CatalogModel{Protocol: agent.OpenAI, Model: "text-only", Price: flat, ImageInput: agent.ImagesUnsupported}
	unknown := port.CatalogModel{Protocol: agent.OpenAI, Model: "unknown", Price: flat}

	_, emptyErr := store.CatalogFetchedAt(ctx)
	if err := store.ReplaceCatalog(ctx, []port.CatalogModel{
		{Protocol: agent.Anthropic, Model: "gone", Price: flat},
		{Protocol: agent.Anthropic, Model: "kept", Price: flat},
	}, first); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceCatalog(ctx, []port.CatalogModel{kept, textOnly, unknown}, second); err != nil {
		t.Fatal(err)
	}

	if !errors.Is(emptyErr, port.ErrNotFound) {
		t.Fatalf("CatalogFetchedAt on an empty catalog = %v, want ErrNotFound", emptyErr)
	}
	if _, err := store.CatalogModel(ctx, agent.Anthropic, "gone"); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("a model missing from the latest fetch: %v, want ErrNotFound", err)
	}
	for _, want := range []port.CatalogModel{kept, textOnly, unknown} {
		got, err := store.CatalogModel(ctx, want.Protocol, want.Model)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s = %+v, %v, want %+v", want.Model, got, err, want)
		}
	}
	at, err := store.CatalogFetchedAt(ctx)
	if err != nil || !at.Equal(second) {
		t.Fatalf("CatalogFetchedAt = %v, %v, want %v", at, err, second)
	}
}
