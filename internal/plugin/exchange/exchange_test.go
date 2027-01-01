package exchange

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type memorySnapshots struct {
	mu    sync.Mutex
	saved map[string]Snapshot
}

func (m *memorySnapshots) Save(_ context.Context, s Snapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.saved[s.day()]; !ok {
		m.saved[s.day()] = s
	}
	return nil
}

func (m *memorySnapshots) Between(_ context.Context, since, until time.Time, codes []string) ([]Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Snapshot
	for _, s := range m.saved {
		if s.Date.Before(since) || s.Date.After(until) {
			continue
		}
		rates := map[string]json.Number{}
		for _, code := range codes {
			if v, ok := s.Rates[code]; ok {
				rates[code] = v
			}
		}
		out = append(out, Snapshot{Date: s.Date, Rates: rates})
	}
	slices.SortFunc(out, func(a, b Snapshot) int { return a.Date.Compare(b.Date) })
	return out, nil
}

// days 里没有的日子当作数据源没有，wrong 里的日子返回前一天的数据，broken 里的日子请求失败。
type fakeSource struct {
	latest string
	days   map[string]map[string]json.Number
	wrong  map[string]bool
	broken map[string]bool

	mu        sync.Mutex
	downloads map[string]int
}

func (f *fakeSource) Latest(context.Context) (Snapshot, error) {
	if f.broken["latest"] {
		return Snapshot{}, &Unavailable{Reason: "连接汇率数据源超时"}
	}
	return NewSnapshot(f.latest, f.days[f.latest])
}

func (f *fakeSource) Day(_ context.Context, day time.Time) (Snapshot, error) {
	key := day.Format(time.DateOnly)
	f.mu.Lock()
	f.downloads[key]++
	f.mu.Unlock()
	switch {
	case f.broken[key]:
		return Snapshot{}, &Unavailable{Reason: "汇率数据源返回 HTTP 503"}
	case f.wrong[key]:
		return NewSnapshot(day.AddDate(0, 0, -1).Format(time.DateOnly), f.days[key])
	}
	rates, ok := f.days[key]
	if !ok {
		return Snapshot{}, ErrNoSnapshot
	}
	return NewSnapshot(key, rates)
}

func rates(cny, jpy string) map[string]json.Number {
	return map[string]json.Number{"usd": "1", "cny": json.Number(cny), "jpy": json.Number(jpy), "vnd": "25984.23875777", "btc": "1.9559239e-05"}
}

func newTestService(source *fakeSource, store *memorySnapshots) *service {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &service{snapshots: store, source: source, logger: logger, history: newHistory(store, source, logger)}
}

func TestConversionRepliesFollowTheDefaultListTheGivenTargetsAndTheRoundingRule(t *testing.T) {
	source := &fakeSource{latest: "2026-12-31", days: map[string]map[string]json.Number{"2026-12-31": rates("6.66410923", "162.42226684")}, downloads: map[string]int{}}
	s := newTestService(source, &memorySnapshots{saved: map[string]Snapshot{}})
	date := "数据日期：2026-12-31"
	tests := []struct {
		args string
		want []string
	}{
		{"", []string{"100 美元（USD） = 666.41 人民币（CNY）", "100 日元（JPY） = 4.10 人民币（CNY）", date}},
		{"美元", []string{"100 美元（USD）", "= 666.41 人民币（CNY）", "= 16242.23 日元（JPY）", date}},
		{"12.5 人民币", []string{"12.5 人民币（CNY）", "= 1.88 美元（USD）", "= 304.66 日元（JPY）", date}},
		{"usd 500 人民币", []string{"500 美元（USD）", "= 3332.05 人民币（CNY）", date}},
		{"1越南盾 usd 美金 CNY 越南盾", []string{"1 越南盾（VND）", "= 0.000038 美元（USD）", "= 0.00026 人民币（CNY）", "= 1.00 越南盾（VND）", date}},
		{"100usd btc 火星币", []string{"100 美元（USD）", "= 0.0020 比特币（BTC）", "认不出：火星币", date}},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			reply, err := s.query(context.Background(), plugin.Call{Args: tt.args})
			if err != nil || reply.Text != strings.Join(tt.want, "\n") {
				t.Fatalf("query(%q) = %q, %v, want %q", tt.args, reply.Text, err, strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestGluedCurrenciesAreSplitOnlyWhenEveryPartIsKnown(t *testing.T) {
	tests := map[string][]string{
		"100美元日元":    {"100", "美元", "日元"},
		"美元100 兑 日元": {"美元", "100", "日元"},
		"12.5美元兑换日元": {"12.5", "美元", "日元"},
		"美元日元90天":    {"美元", "日元", "90天"},
		"usdthb":     {"USD", "THB"},
		"1001inch":   {"100", "1INCH"},
		"波斯尼亚-黑塞哥维那可兑换马克": {"波斯尼亚-黑塞哥维那可兑换马克"},
		"美元怎么样":  {"美元怎么样"},
		"100火星币": {"100火星币"},
		"，":      nil,
	}
	for text, want := range tests {
		if got := fields(text); !slices.Equal(got, want) {
			t.Errorf("fields(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestTrendFillsMissingDaysOnceReusesThemAndRetriesOnlyWhatFailed(t *testing.T) {
	days := map[string]map[string]json.Number{}
	for i, cny := range []string{"6.60", "6.61", "6.62", "6.63", "6.64", "6.65", "6.66"} {
		days[time.Date(2026, 12, 25+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)] = rates(cny, "160")
	}
	delete(days, "2026-12-27")
	source := &fakeSource{
		latest:    "2026-12-31",
		days:      days,
		wrong:     map[string]bool{"2026-12-28": true},
		broken:    map[string]bool{"2026-12-29": true},
		downloads: map[string]int{},
	}
	store := &memorySnapshots{saved: map[string]Snapshot{}}
	trend := func() plugin.Reply {
		t.Helper()
		reply, err := newTestService(source, store).query(context.Background(), plugin.Call{Args: "走势 美元 日元 7天"})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}

	first := trend()
	if first.HTML == "" || !strings.Contains(first.Text, "2026-12-25 至 2026-12-31") {
		t.Fatalf("first trend = %q, want the chart drawn from the days it has", first.Text)
	}
	if _, ok := store.saved["2026-12-28"]; ok {
		t.Fatal("a snapshot dated another day was saved")
	}
	if len(store.saved) != 4 {
		t.Fatalf("saved %d days, want the 4 valid ones", len(store.saved))
	}

	delete(source.broken, "2026-12-29")
	trend()
	for day, n := range source.downloads {
		want := 1
		if day == "2026-12-27" || day == "2026-12-28" || day == "2026-12-29" {
			want = 2
		}
		if n != want {
			t.Fatalf("%s was downloaded %d times, want %d", day, n, want)
		}
	}
	if _, ok := store.saved["2026-12-29"]; !ok {
		t.Fatal("the day that failed before was not saved after it came back")
	}
}
