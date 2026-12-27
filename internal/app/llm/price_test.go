package llm

import (
	"errors"
	"maps"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

func TestAFailedOrEmptyFetchNeverReplacesThePreviousCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		previous := map[catalogKey]port.CatalogModel{{agentrules.Anthropic, "model"}: {Price: agentrules.Price{Rates: agentrules.Rates{Input: 3_000_000}}}}
		stale := time.Now().Add(-25 * time.Hour)
		m.catalog, m.catalogAt = maps.Clone(previous), stale
		s := newService(m, &fakeLLM{})
		su := asSuperUser(t, s.SuperUser)

		m.remoteErr = errors.New("连不上")
		failed := s.RefreshCatalog(t.Context())
		m.remoteErr = nil
		empty := s.RefreshCatalog(t.Context())
		_, _, manual := su.RefreshCatalog(t.Context())

		if failed == nil || empty == nil || !errors.Is(manual, ErrCatalogFetch) || m.fetches != 3 {
			t.Fatalf("refresh with a failed fetch = %v, with an empty catalog = %v, by a super user with an empty catalog = %v after %d fetches, want all three to fetch and fail", failed, empty, manual, m.fetches)
		}
		if !reflect.DeepEqual(m.catalog, previous) || !m.catalogAt.Equal(stale) {
			t.Fatalf("catalog = %+v fetched at %v, want the previous one", m.catalog, m.catalogAt)
		}
	})
}
