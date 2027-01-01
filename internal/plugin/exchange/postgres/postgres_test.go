package postgres_test

import (
	"context"
	"encoding/json"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange/postgres"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Run(m, os.Getenv("ZEFIRO_NO_DOCKER")))
}

func snapshot(t *testing.T, day string, rates map[string]json.Number) exchange.Snapshot {
	t.Helper()
	s, err := exchange.NewSnapshot(day, rates)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func same(a, b json.Number) bool {
	x, okX := new(big.Rat).SetString(string(a))
	y, okY := new(big.Rat).SetString(string(b))
	return okX && okY && x.Cmp(y) == 0
}

func TestAStoredDayKeepsItsFirstSnapshotAndReadsBackOnlyTheAskedCodes(t *testing.T) {
	ctx := context.Background()
	store := postgres.New(pgtest.NewDatabase(t, "exchange", postgres.Migrations))
	first := snapshot(t, "2026-05-06", map[string]json.Number{"usd": "1", "cny": "6.66410923", "btc": "1.9559239e-05"})
	for _, s := range []exchange.Snapshot{
		first,
		snapshot(t, "2026-05-06", map[string]json.Number{"usd": "1", "cny": "7"}),
		snapshot(t, "2026-05-08", map[string]json.Number{"usd": "1", "jpy": "162.42226684"}),
		snapshot(t, "2026-05-09", map[string]json.Number{"usd": "1", "cny": "6.7"}),
	} {
		if err := store.Save(ctx, s); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.Between(ctx, first.Date, first.Date.AddDate(0, 0, 2), []string{"cny", "btc"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Date.Format(time.DateOnly) != "2026-05-06" || got[1].Date.Format(time.DateOnly) != "2026-05-08" {
		t.Fatalf("Between returned %v, want 2026-05-06 and 2026-05-08", got)
	}
	if r := got[0].Rates; len(r) != 2 || !same(r["cny"], "6.66410923") || !same(r["btc"], "1.9559239e-05") {
		t.Fatalf("rates of 2026-05-06 = %v, want the first saved cny and btc only", r)
	}
	if len(got[1].Rates) != 0 {
		t.Fatalf("rates of 2026-05-08 = %v, want none of the asked codes", got[1].Rates)
	}
}
