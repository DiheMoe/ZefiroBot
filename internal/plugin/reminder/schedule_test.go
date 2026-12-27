package reminder

import (
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
)

func beijingTime(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.ParseInLocation(timeLayout, s, timezone.Beijing)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestNextFollowsTheRepeatOnTheBeijingCalendar(t *testing.T) {
	tests := []struct {
		name   string
		repeat Repeat
		first  string
		after  string
		want   string
	}{
		{"daily fires the next day", Daily, "2026-12-10 18:00", "2026-12-10 18:00", "2026-12-11 18:00"},
		{"daily skips the days it missed", Daily, "2026-12-10 18:00", "2026-12-13 20:00", "2026-12-14 18:00"},
		{"weekly fires a week later", Weekly, "2026-12-10 18:00", "2026-12-10 18:00", "2026-12-17 18:00"},
		{"monthly on the 31st fires on the last day of February", Monthly, "2027-01-31 09:00", "2027-01-31 09:00", "2027-02-28 09:00"},
		{"monthly goes back to the 31st after February", Monthly, "2027-01-31 09:00", "2027-02-28 09:00", "2027-03-31 09:00"},
		{"monthly keeps its day after ten years", Monthly, "2026-12-31 09:00", "2036-12-30 10:00", "2036-12-31 09:00"},
		{"monthly counts Beijing days, not UTC days", Monthly, "2027-03-01 00:30", "2027-03-01 00:30", "2027-04-01 00:30"},
		{"yearly on February 29 fires on February 28", Yearly, "2028-02-29 08:00", "2028-02-29 08:00", "2029-02-28 08:00"},
		{"yearly on February 29 returns in the next leap year", Yearly, "2028-02-29 08:00", "2031-03-01 00:00", "2032-02-29 08:00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := beijingTime(t, tt.first).UTC()
			got := tt.repeat.Next(first, beijingTime(t, tt.after))
			if want := beijingTime(t, tt.want); !got.Equal(want) {
				t.Fatalf("Next = %s, want %s", got.In(timezone.Beijing).Format(timeLayout), tt.want)
			}
		})
	}
}
