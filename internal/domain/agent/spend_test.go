package agent

import (
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
)

func TestLastMonthFollowsTheBeijingCalendarAcrossNewYear(t *testing.T) {
	beijing := func(year int, month time.Month) time.Time {
		return time.Date(year, month, 1, 0, 0, 0, 0, timezone.Beijing)
	}
	got := LastMonth(time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC))
	if !got.From.Equal(beijing(2026, 12)) || !got.Until.Equal(beijing(2027, 1)) || got.Label != "上月（2026-12）" {
		t.Fatalf("LastMonth = %v to %v %q, want December 2026", got.From, got.Until, got.Label)
	}
}
