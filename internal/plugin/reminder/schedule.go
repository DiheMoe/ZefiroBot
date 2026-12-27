package reminder

import (
	"errors"
	"slices"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
)

type Repeat string

const (
	Once    Repeat = "once"
	Daily   Repeat = "daily"
	Weekly  Repeat = "weekly"
	Monthly Repeat = "monthly"
	Yearly  Repeat = "yearly"
)

var repeats = []string{string(Once), string(Daily), string(Weekly), string(Monthly), string(Yearly)}

func ParseRepeat(s string) (Repeat, bool) {
	return Repeat(s), slices.Contains(repeats, s)
}

func (r Repeat) label() string {
	switch r {
	case Daily:
		return "每天"
	case Weekly:
		return "每周"
	case Monthly:
		return "每月"
	case Yearly:
		return "每年"
	}
	return "一次"
}

const (
	minLead = time.Minute
	maxLead = 366 * 24 * time.Hour
)

var (
	errTooSoon = errors.New("第一次提醒不到 1 分钟以后")
	errTooFar  = errors.New("第一次提醒超过 366 天以后")
)

func checkFirst(at, now time.Time) error {
	switch lead := at.Sub(now); {
	case lead < minLead:
		return errTooSoon
	case lead > maxLead:
		return errTooFar
	}
	return nil
}

// 每月的 29 到 31 日在没有这一天的月份落在月底，每年的 2 月 29 日在平年落在 2 月 28 日。
// 每次都从 first 算，不从上一次提醒的时间往后加，这样下一次仍然回到原来的日子。
func (r Repeat) Next(first, after time.Time) time.Time {
	f := first.In(timezone.Beijing)
	var step func(n int) time.Time
	var longest time.Duration
	switch r {
	case Daily:
		step, longest = func(n int) time.Time { return f.AddDate(0, 0, n) }, 24*time.Hour
	case Weekly:
		step, longest = func(n int) time.Time { return f.AddDate(0, 0, 7*n) }, 7*24*time.Hour
	case Monthly:
		step, longest = func(n int) time.Time { return addMonths(f, n) }, 31*24*time.Hour
	case Yearly:
		step, longest = func(n int) time.Time { return addMonths(f, 12*n) }, 366*24*time.Hour
	default:
		return time.Time{}
	}
	// 每一步最长是 longest，所以第 n 次不会晚于 after，从这里往后找只要几步。
	n := max(int(after.Sub(first)/longest), 0)
	for !step(n).After(after) {
		n++
	}
	return step(n)
}

func addMonths(t time.Time, n int) time.Time {
	y, m, d := t.Date()
	start := time.Date(y, m+time.Month(n), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	last := start.AddDate(0, 1, -1).Day()
	return start.AddDate(0, 0, min(d, last)-1)
}
