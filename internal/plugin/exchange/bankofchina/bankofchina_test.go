package bankofchina

import (
	"os"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
)

func TestTheSavedBOCPageParsesIntoEveryRowIncludingItsEmptyCells(t *testing.T) {
	page, err := os.ReadFile("testdata/enindex_1619_1.html")
	if err != nil {
		t.Fatal(err)
	}
	rates, err := parse(page)
	if err != nil {
		t.Fatal(err)
	}
	if len(rates) != 45 || rates[0].Code != "AED" || rates[44].Code != "ZMW" {
		t.Fatalf("parsed %d rows, want the 45 rows from AED to ZMW", len(rates))
	}
	published := time.Date(2026, 12, 10, 18, 49, 57, 0, timezone.Beijing)
	want := map[string][5]string{
		"AED": {"180.38", "180.38", "182.92", "182.92", "181.94"},
		"AUD": {"438.01", "438.01", "441.5", "441.5", "441.06"},
		"BND": {"", "474.92", "", "557.52", "516.88"},
		"JPY": {"4.1252", "4.1252", "4.157", "4.157", "4.1567"},
		"KWD": {"", "1890.32", "", "2357.6", "2122.33"},
		"USD": {"666.15", "666.15", "668.96", "668.96", "670.53"},
		"VND": {"", "0.0244", "", "0.027", "0.0257"},
		"ZMW": {"27.76", "", "34.62", "", "30.63"},
	}
	found := 0
	for _, r := range rates {
		if !r.PublishedAt.Equal(published) {
			t.Fatalf("%s was published at %v, want %v", r.Code, r.PublishedAt, published)
		}
		w, ok := want[r.Code]
		if !ok {
			continue
		}
		found++
		var got [5]string
		for i, d := range r.Prices {
			if d != nil {
				got[i] = d.String()
			}
		}
		if got != w {
			t.Fatalf("%s = %q, want %q", r.Code, got, w)
		}
	}
	if found != len(want) {
		t.Fatalf("found %d of the %d checked currencies", found, len(want))
	}
}
