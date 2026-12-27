package llm

import (
	"cmp"
	"context"
	"slices"
	"time"

	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	UsageDays   = 30
	UsageMonths = 12
	usagePeople = 20
)

type UsageTrend struct {
	Periods []agentrules.PeriodSpend
	Total   agentrules.Spend
	At      time.Time
}

type NamedSpend struct {
	ID      string
	Name    string
	Avatar  string
	Private bool
	agentrules.Spend
}

// 按群时所有私聊合成一行，这一行的 Private 是 true，ID 为空。
type UsageRanking struct {
	Rows       []NamedSpend
	Others     agentrules.Spend
	OtherCount int
	Total      agentrules.Spend
	At         time.Time
}

// Budget 和 Left 为 nil 表示不限。
// 超级用户不受预算的限制，所以他们的 Budget 总是 nil，GlobalUsedUp 总是 false。
type MyUsage struct {
	Today        agentrules.MicroUSD
	Month        agentrules.MicroUSD
	Budget       *agentrules.MicroUSD
	Left         *agentrules.MicroUSD
	GlobalUsedUp bool
}

func (s *Service) MyUsage(ctx context.Context, actor plugin.Actor) (MyUsage, error) {
	now := time.Now()
	today, err := s.d.Usage.SpentBy(ctx, agentrules.DayStart(now), actor.ID)
	if err != nil {
		return MyUsage{}, err
	}
	month, err := s.d.Usage.SpentBy(ctx, agentrules.MonthStart(now), actor.ID)
	if err != nil {
		return MyUsage{}, err
	}
	settings, err := s.d.Settings.Settings(ctx)
	if err != nil {
		return MyUsage{}, err
	}
	usage := MyUsage{Today: today, Month: month}
	if s.exempt(actor.ID) {
		return usage, nil
	}
	if b := settings.PersonalBudget; b != nil {
		usage.Budget, usage.Left = b, new(max(*b-today, 0))
	}
	usage.GlobalUsedUp, err = s.globalBudgetUsed(ctx, settings, now)
	if err != nil {
		return MyUsage{}, err
	}
	return usage, nil
}

func (su *SuperUser) UsageByDay(ctx context.Context) (UsageTrend, error) {
	now := time.Now()
	today := agentrules.DayStart(now)
	starts := make([]time.Time, UsageDays)
	for i := range starts {
		starts[i] = today.AddDate(0, 0, i+1-UsageDays)
	}
	return su.usageTrend(ctx, starts, now)
}

func (su *SuperUser) UsageByMonth(ctx context.Context) (UsageTrend, error) {
	now := time.Now()
	month := agentrules.MonthStart(now)
	starts := make([]time.Time, UsageMonths)
	for i := range starts {
		starts[i] = month.AddDate(0, i+1-UsageMonths, 0)
	}
	return su.usageTrend(ctx, starts, now)
}

func (su *SuperUser) usageTrend(ctx context.Context, starts []time.Time, now time.Time) (UsageTrend, error) {
	periods, err := su.s.d.Usage.SpendByPeriod(ctx, starts)
	if err != nil {
		return UsageTrend{}, err
	}
	slices.Reverse(periods)
	trend := UsageTrend{Periods: periods, At: now}
	for _, p := range periods {
		trend.Total = trend.Total.Add(p.Spend)
	}
	return trend, nil
}

func (su *SuperUser) usageSince(ctx context.Context, today bool) (agentrules.UsageSummary, time.Time, error) {
	now := time.Now()
	since := agentrules.MonthStart(now)
	if today {
		since = agentrules.DayStart(now)
	}
	sum, err := su.s.d.Usage.SumUsage(ctx, since)
	return sum, now, err
}

func (su *SuperUser) UsageByWorkspace(ctx context.Context, today bool) (UsageRanking, error) {
	sum, now, err := su.usageSince(ctx, today)
	if err != nil {
		return UsageRanking{}, err
	}
	ranking := UsageRanking{Total: sum.Spend, At: now}
	var private agentrules.Spend
	for _, st := range sum.Workspaces {
		if st.Workspace.Kind == plugin.Private {
			private = private.Add(st.Spend)
			continue
		}
		ranking.Rows = append(ranking.Rows, NamedSpend{ID: st.Workspace.ID, Spend: st.Spend})
	}
	if private.Calls > 0 {
		ranking.Rows = append(ranking.Rows, NamedSpend{Private: true, Spend: private})
		slices.SortStableFunc(ranking.Rows, func(a, b NamedSpend) int { return cmp.Compare(b.Cost, a.Cost) })
	}
	return ranking, su.s.nameGroups(ctx, ranking.Rows, now)
}

func (su *SuperUser) UsageByRequester(ctx context.Context, today bool) (UsageRanking, error) {
	sum, now, err := su.usageSince(ctx, today)
	if err != nil {
		return UsageRanking{}, err
	}
	ranking := UsageRanking{Total: sum.Spend, At: now}
	for i, r := range sum.Requesters {
		if i >= usagePeople {
			ranking.Others = ranking.Others.Add(r.Spend)
			ranking.OtherCount++
			continue
		}
		ranking.Rows = append(ranking.Rows, NamedSpend{ID: r.RequesterID, Private: r.Private, Spend: r.Spend})
	}
	if err := su.s.namePeople(ctx, ranking.Rows, now); err != nil {
		return ranking, err
	}
	return ranking, su.s.addAvatars(ctx, ranking.Rows)
}
