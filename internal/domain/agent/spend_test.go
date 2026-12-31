package agent

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
)

func beijing(year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, timezone.Beijing)
}

func TestLastMonthIsTheWholePreviousCalendarMonthInBeijingEvenAcrossNewYear(t *testing.T) {
	tests := []struct {
		name      string
		now       time.Time
		from      time.Time
		wantLabel string
	}{
		{"mid january", beijing(2027, 1, 15, 10, 0), beijing(2026, 12, 1, 0, 0), "上月（2026-12）"},
		{"the first minute of the year in beijing is still december in utc", time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC), beijing(2026, 12, 1, 0, 0), "上月（2026-12）"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := LastMonth(tt.now)
			until := tt.from.AddDate(0, 1, 0)
			if !got.From.Equal(tt.from) || !got.Until.Equal(until) || got.Label != tt.wantLabel {
				t.Fatalf("LastMonth(%v) = %v to %v %q, want %v to %v %q", tt.now, got.From, got.Until, got.Label, tt.from, until, tt.wantLabel)
			}
		})
	}
}

func TestAMonthOrDatesCoverWholeBeijingDaysIncludingBothEnds(t *testing.T) {
	now := beijing(2030, 1, 1, 0, 0)
	tests := []struct {
		args      string
		from      time.Time
		until     time.Time
		wantLabel string
	}{
		{"2026-12", beijing(2026, 12, 1, 0, 0), beijing(2027, 1, 1, 0, 0), "2026-12"},
		{"2026-12-31", beijing(2026, 12, 31, 0, 0), beijing(2027, 1, 1, 0, 0), "2026-12-31"},
		{"2026-12-25 2027-01-01", beijing(2026, 12, 25, 0, 0), beijing(2027, 1, 2, 0, 0), "2026-12-25 至 2027-01-01"},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			p, err := ParseUsagePeriod(strings.Fields(tt.args))
			if err != nil {
				t.Fatal(err)
			}
			got := p(now)
			if !got.From.Equal(tt.from) || !got.Until.Equal(tt.until) || got.Label != tt.wantLabel {
				t.Fatalf("%s = %v to %v %q, want %v to %v %q", tt.args, got.From, got.Until, got.Label, tt.from, tt.until, tt.wantLabel)
			}
		})
	}
}

func TestAPeriodThatHasNotEndedSaysWhenItWasCounted(t *testing.T) {
	p, err := ParseUsagePeriod([]string{"2026-12"})
	if err != nil {
		t.Fatal(err)
	}
	if got := p(beijing(2026, 12, 31, 15, 4)).Label; got != "2026-12（截至 12-31 15:04）" {
		t.Fatalf("label before the month ends = %q", got)
	}
	if got := p(beijing(2027, 1, 1, 0, 0)).Label; got != "2026-12" {
		t.Fatalf("label once the month has ended = %q", got)
	}
}

func TestParseUsagePeriodRejectsWhatIsNotAValidPeriodInsteadOfFallingBack(t *testing.T) {
	tests := []struct {
		args string
		want error
	}{
		{"2026-13", ErrBadPeriod},
		{"2026-02-30", ErrBadPeriod},
		{"2027-01-01 2026-12-25", ErrReversedPeriod},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			if _, err := ParseUsagePeriod(strings.Fields(tt.args)); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}
