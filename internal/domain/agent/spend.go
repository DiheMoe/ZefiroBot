package agent

import (
	"errors"
	"fmt"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// Cost 不包括 Unpriced 那几次调用的花费。
type Spend struct {
	Calls    int64
	Unpriced int64
	Cost     MicroUSD
}

func (s Spend) Add(o Spend) Spend {
	return Spend{Calls: s.Calls + o.Calls, Unpriced: s.Unpriced + o.Unpriced, Cost: s.Cost + o.Cost}
}

type ModelUsage struct {
	Model string
	Usage Usage
	Spend
}

// 同一个人在群里和私聊里的花费分开算，所以同一个 RequesterID 可能出现两次。
type RequesterSpend struct {
	RequesterID string
	Private     bool
	Spend
}

type PeriodSpend struct {
	Start time.Time
	Spend
}

type WorkspaceSpend struct {
	Workspace plugin.Workspace
	Spend
}

// Incomplete 是服务商没有给出最终用量的调用次数，它们的花费只按已经收到的部分算。
// 三个列表都要按花费从多到少排列，全局预算的提醒把 Requesters 的第一个当成花得最多的人。
type UsageSummary struct {
	Spend
	Incomplete int64
	Models     []ModelUsage
	Requesters []RequesterSpend
	Workspaces []WorkspaceSpend
}

var (
	ErrBadPeriod      = errors.New("看不懂这个时间")
	ErrReversedPeriod = errors.New("结束日期早于开始日期")
)

// Span 是北京时间的一段时间，含 From，不含 Until。
type Span struct {
	From  time.Time
	Until time.Time
	Label string
}

type Period func(now time.Time) Span

func Today(now time.Time) Span {
	day := DayStart(now)
	return Span{From: day, Until: day.AddDate(0, 0, 1), Label: "今天"}
}

func ThisMonth(now time.Time) Span {
	month := MonthStart(now)
	return Span{From: month, Until: month.AddDate(0, 1, 0), Label: "本月"}
}

func LastMonth(now time.Time) Span {
	month := MonthStart(now).AddDate(0, -1, 0)
	return Span{From: month, Until: month.AddDate(0, 1, 0), Label: "上月（" + month.Format("2006-01") + "）"}
}

func LastDays(n int) Period {
	return func(now time.Time) Span {
		until := DayStart(now).AddDate(0, 0, 1)
		return Span{From: until.AddDate(0, 0, -n), Until: until, Label: fmt.Sprintf("最近 %d 天", n)}
	}
}

func LastMonths(n int) Period {
	return func(now time.Time) Span {
		until := MonthStart(now).AddDate(0, 1, 0)
		return Span{From: until.AddDate(0, -n, 0), Until: until, Label: fmt.Sprintf("最近 %d 个月", n)}
	}
}

// 区间含首尾两天，月和日可以不补零。
func ParseUsagePeriod(fields []string) (Period, error) {
	if len(fields) == 1 {
		switch fields[0] {
		case "今天":
			return Today, nil
		case "本月":
			return ThisMonth, nil
		case "上月":
			return LastMonth, nil
		}
		if month, err := time.ParseInLocation("2006-1", fields[0], timezone.Beijing); err == nil {
			return fixedSpan(Span{From: month, Until: month.AddDate(0, 1, 0), Label: month.Format("2006-01")}), nil
		}
	}
	if len(fields) == 0 || len(fields) > 2 {
		return nil, ErrBadPeriod
	}
	days := make([]time.Time, len(fields))
	for i, f := range fields {
		day, err := time.ParseInLocation("2006-1-2", f, timezone.Beijing)
		if err != nil {
			return nil, ErrBadPeriod
		}
		days[i] = day
	}
	first, last := days[0], days[len(days)-1]
	if last.Before(first) {
		return nil, ErrReversedPeriod
	}
	label := first.Format(time.DateOnly)
	if !last.Equal(first) {
		label += " 至 " + last.Format(time.DateOnly)
	}
	return fixedSpan(Span{From: first, Until: last.AddDate(0, 0, 1), Label: label}), nil
}

// 没过完的一段写明统计到什么时候，免得当成全部。
func fixedSpan(s Span) Period {
	return func(now time.Time) Span {
		span := s
		if now.Before(span.Until) {
			span.Label += "（截至 " + now.In(timezone.Beijing).Format("01-02 15:04") + "）"
		}
		return span
	}
}
