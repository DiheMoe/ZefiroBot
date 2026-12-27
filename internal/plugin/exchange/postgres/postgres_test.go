package postgres_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"

	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange/postgres"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Run(m, os.Getenv("ZEFIRO_NO_DOCKER")))
}

func rate(t *testing.T, code string, at time.Time, prices ...string) exchange.Rate {
	t.Helper()
	var parsed [5]*exchange.Decimal
	for i, s := range prices {
		if s == "" {
			continue
		}
		d, ok := exchange.ParseDecimal(s)
		if !ok {
			t.Fatalf("ParseDecimal(%q) failed", s)
		}
		parsed[i] = &d
	}
	return exchange.Rate{Code: code, PublishedAt: at, Prices: parsed}
}

func prices(r exchange.Rate) [5]string {
	var out [5]string
	for i, d := range r.Prices {
		if d != nil {
			out[i] = d.String()
		}
	}
	return out
}

func TestSavingIsIdempotentAndAStoredRowDoesNotBlockNewRows(t *testing.T) {
	ctx := context.Background()
	rates := postgres.New(pgtest.NewDatabase(t, "exchange", postgres.Migrations))
	first := time.Date(2026, 12, 10, 18, 49, 57, 0, timezone.Beijing)
	later := first.Add(30 * time.Minute)
	usd := rate(t, "USD", first, "666.15", "666.15", "668.96", "668.96", "670.53")
	eur := rate(t, "EUR", first, "", "780.1", "", "800", "790.25")
	newer := rate(t, "USD", later, "441.5", "0.0244", "", "2357.6", "670.50")

	for i, want := range []int{2, 0} {
		if n, err := rates.Save(ctx, []exchange.Rate{usd, eur}); err != nil || n != want {
			t.Fatalf("save %d stored %d rows, %v, want %d", i+1, n, err, want)
		}
	}
	if n, err := rates.Save(ctx, []exchange.Rate{usd, newer, eur}); err != nil || n != 1 {
		t.Fatalf("saving a new row next to stored ones stored %d rows, %v, want 1", n, err)
	}

	for _, want := range []exchange.Rate{newer, eur} {
		got, ok, err := rates.Latest(ctx, want.Code)
		if err != nil || !ok || !got.PublishedAt.Equal(want.PublishedAt) || prices(got) != prices(want) {
			t.Fatalf("latest %s = %v at %v, %v, %v, want %q at %v", want.Code, prices(got), got.PublishedAt, ok, err, prices(want), want.PublishedAt)
		}
	}
	points, err := rates.Middles(ctx, "USD", first)
	if err != nil || len(points) != 2 || points[0].Middle.String() != "670.53" || points[1].Middle.String() != "670.50" {
		t.Fatalf("middles of USD = %v, %v, want 670.53 then 670.50", points, err)
	}
}
