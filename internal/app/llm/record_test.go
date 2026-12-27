package llm

import (
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

func recordCall(t *testing.T, s *Service, m *fakeStore, model string, usage agentrules.Usage, b Billing) {
	t.Helper()
	s.RecordCall(t.Context(), ResolvedModel{Provider: m.providers[0]}, port.LLMRequest{Model: model}, port.LLMResponse{Usage: usage}, port.PurposeReply, time.Now(), b)
}

func TestEachCallIsPricedByItsManualPriceThenByTheCatalogPriceOfItsProtocolAndOtherwiseLeftUnpriced(t *testing.T) {
	m := newFakeStore()
	m.prices[priceKey{1, "model"}] = agentrules.Rates{Input: 2_000_000}
	m.prices[priceKey{2, "other"}] = agentrules.Rates{Input: 9_000_000}
	m.catalog[catalogKey{agentrules.Anthropic, "model"}] = port.CatalogModel{Price: agentrules.Price{Rates: agentrules.Rates{Input: 7_000_000}}}
	m.catalog[catalogKey{agentrules.Anthropic, "other"}] = port.CatalogModel{Price: agentrules.Price{Rates: agentrules.Rates{Input: 4_000_000}}}
	m.catalog[catalogKey{agentrules.OpenAI, "third"}] = port.CatalogModel{Price: agentrules.Price{Rates: agentrules.Rates{Input: 5_000_000}}}
	s := newService(m, &fakeLLM{})

	for _, model := range []string{"model", "other", "third"} {
		recordCall(t, s, m, model, agentrules.Usage{Input: 1500}, Billing{})
	}

	var got []string
	for _, r := range m.usage {
		got = append(got, fmt.Sprintf("%s %v %d", r.Model, r.Priced, r.Cost))
	}
	if want := []string{"model true 3000", "other true 6000", "third false 0"}; !slices.Equal(got, want) {
		t.Fatalf("usage records = %q, want %q", got, want)
	}
}

func TestUsageIsStillRecordedWhenThePriceLookupTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.prices[priceKey{1, "model"}] = agentrules.Rates{Input: 2_000_000}
		m.pricesHang = true
		s := newService(m, &fakeLLM{})

		recordCall(t, s, m, "model", agentrules.Usage{Input: 1500}, Billing{})

		if len(m.usage) != 1 || m.usage[0].Priced || m.usage[0].Usage.Input != 1500 {
			t.Fatalf("usage records = %+v, want one unpriced record with the tokens", m.usage)
		}
	})
}
