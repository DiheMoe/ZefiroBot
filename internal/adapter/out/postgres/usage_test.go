package postgres

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestSettingAPriceFillsInTheCostOfEarlierUnpricedCallsAndNeverOverwritesARecordedCostEvenZero(t *testing.T) {
	ctx := context.Background()
	_, providers, pool := newAgentStores(t)
	store := NewUsageLog(pool)
	if err := providers.AddProvider(ctx, port.Provider{Name: "relay", Protocol: agent.Anthropic, BaseURL: "https://relay.example", APIKey: "sk-relay-0000"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	relay, err := providers.ProviderByName(ctx, "relay")
	if err != nil {
		t.Fatal(err)
	}
	base := port.UsageRecord{
		Workspace:   plugin.Workspace{Kind: plugin.Group, ID: "g"},
		RequesterID: "u",
		ProviderID:  relay.ID,
		Protocol:    agent.Anthropic,
		Model:       "m",
		Purpose:     port.PurposeReply,
		StartedAt:   time.Now(),
	}
	reply, priced, compaction, other, free, tool := base, base, base, base, base, base
	reply.Usage = agent.Usage{Input: 1_000_000, Output: 100_000}
	priced.Usage, priced.Cost, priced.Priced = agent.Usage{Input: 1_000_000}, 1234, true
	compaction.Purpose, compaction.Usage = port.PurposeCompaction, agent.Usage{Input: 500_000}
	other.Model, other.Usage = "other", agent.Usage{Input: 1_000_000}
	free.Usage, free.Priced = agent.Usage{Input: 1_000_000}, true
	tool.ProviderID, tool.Protocol, tool.Model, tool.Purpose, tool.Cost, tool.Priced = 0, "", "web_search", port.PurposeTool, 8000, true
	for _, r := range []port.UsageRecord{reply, priced, compaction, other, free, tool} {
		if err := store.RecordUsage(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	svc := llm.New(llm.Deps{Providers: providers, Prices: NewPrices(pool), Catalog: NewModelCatalog(pool), Usage: store, Logger: discard})
	su, err := svc.SuperUser(plugin.Actor{SuperUser: true})
	if err != nil {
		t.Fatal(err)
	}

	filled, ok, err := su.SetPrice(ctx, "relay", "m", agent.Rates{Input: 2_000_000, Output: 10_000_000})
	if err != nil || !ok || filled != (llm.FilledCosts{Calls: 2, Cost: 4_000_000}) {
		t.Fatalf("SetPrice = %+v, %v, %v, want 2 calls filled in for $4", filled, ok, err)
	}
	again, err := store.FillCosts(ctx, []port.CallCost{{ID: 1, Cost: 1}, {ID: 2, Cost: 1}})
	if err != nil || len(again) != 0 {
		t.Fatalf("FillCosts on calls that already have a cost = %+v, %v, want none written", again, err)
	}

	rows, err := pool.Query(ctx, "SELECT COALESCE(cost_micro_usd, -1) FROM platform.agent_usage ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	costs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{3_000_000, 1234, 1_000_000, -1, 0, 8000}; !slices.Equal(costs, want) {
		t.Fatalf("stored costs = %v, want %v where -1 is NULL", costs, want)
	}
}

func TestSumUsageSplitsCostsByModelRequesterAndWorkspaceAndCountsCallsWithIncompleteUsageFromMidnightToMidnightInUTC8(t *testing.T) {
	ctx := context.Background()
	store := NewUsageLog(newPlatformDatabase(t))
	now := time.Date(2026, 12, 8, 0, 30, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	group := plugin.Workspace{Kind: plugin.Group, ID: "group-openid"}
	private := plugin.Workspace{Kind: plugin.Private, ID: "user-b"}
	records := []port.UsageRecord{
		{Workspace: group, RequesterID: "user-a", Model: "m1", Usage: agent.Usage{Input: 10}, UsageIncomplete: true, Cost: 100, Priced: true, StartedAt: now.Add(-time.Hour)},
		{Workspace: group, RequesterID: "user-a", Model: "m1", Usage: agent.Usage{Input: 20}, Cost: 200, Priced: true, StartedAt: now.Add(-30 * time.Minute)},
		{Workspace: group, RequesterID: "user-b", Model: "m2", Usage: agent.Usage{Output: 5}, Cost: 50, Priced: true, StartedAt: now},
		{Workspace: private, RequesterID: "user-b", Model: "m2", UsageIncomplete: true, Cost: 300, Priced: true, StartedAt: now},
		{Workspace: group, RequesterID: "user-a", Model: "m1", Purpose: port.PurposeCompaction, Usage: agent.Usage{Input: 3}, Cost: 7, Priced: true, StartedAt: now},
		{Workspace: private, RequesterID: "user-b", Model: "m3", Usage: agent.Usage{Input: 9}, StartedAt: now},
		{Workspace: group, RequesterID: "user-a", Model: "m1", Usage: agent.Usage{Input: 1000}, Cost: 1000, Priced: true, StartedAt: agent.DayStart(now).AddDate(0, 0, 1)},
	}
	for _, r := range records {
		r.ProviderID, r.Protocol = 1, agent.Anthropic
		if r.Purpose == "" {
			r.Purpose = port.PurposeReply
		}
		if err := store.RecordUsage(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.SumUsage(ctx, agent.DayStart(now), agent.DayStart(now).AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}

	want := agent.UsageSummary{
		Spend:      agent.Spend{Calls: 5, Unpriced: 1, Cost: 557},
		Incomplete: 1,
		Models: []agent.ModelUsage{
			{Model: "m2", Usage: agent.Usage{Output: 5}, Spend: agent.Spend{Calls: 2, Cost: 350}},
			{Model: "m1", Usage: agent.Usage{Input: 23}, Spend: agent.Spend{Calls: 2, Cost: 207}},
			{Model: "m3", Usage: agent.Usage{Input: 9}, Spend: agent.Spend{Calls: 1, Unpriced: 1}},
		},
		Requesters: []agent.RequesterSpend{
			{RequesterID: "user-b", Private: true, Spend: agent.Spend{Calls: 2, Unpriced: 1, Cost: 300}},
			{RequesterID: "user-a", Spend: agent.Spend{Calls: 2, Cost: 207}},
			{RequesterID: "user-b", Spend: agent.Spend{Calls: 1, Cost: 50}},
		},
		Workspaces: []agent.WorkspaceSpend{
			{Workspace: private, Spend: agent.Spend{Calls: 2, Unpriced: 1, Cost: 300}},
			{Workspace: group, Spend: agent.Spend{Calls: 3, Cost: 257}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SumUsage =\n%#v\nwant\n%#v", got, want)
	}
}

func TestSpendByPeriodSumsEachDayAndMonthFromMidnightInUTC8UntilTheEndAndLeavesOutEmptyOnes(t *testing.T) {
	ctx := context.Background()
	store := NewUsageLog(newPlatformDatabase(t))
	at := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2026, month, day, hour, minute, 0, 0, time.UTC)
	}
	records := []port.UsageRecord{
		{Cost: 1, Priced: true, StartedAt: at(11, 29, 15, 59)},
		{Cost: 10, Priced: true, StartedAt: at(11, 29, 16, 0)},
		{Cost: 20, Priced: true, StartedAt: at(11, 30, 15, 59)},
		{Cost: 100, Priced: true, StartedAt: at(11, 30, 16, 0)},
		{StartedAt: at(12, 1, 3, 0)},
		{Cost: 200, Priced: true, StartedAt: at(12, 2, 16, 30)},
		{Cost: 400, Priced: true, StartedAt: at(12, 3, 2, 0)},
		{Cost: 1000, Priced: true, StartedAt: at(12, 3, 16, 0)},
	}
	for _, r := range records {
		r.Workspace, r.RequesterID, r.ProviderID, r.Protocol, r.Model, r.Purpose = plugin.Workspace{Kind: plugin.Group, ID: "g"}, "u", 1, agent.Anthropic, "m", port.PurposeReply
		if err := store.RecordUsage(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	now := at(12, 3, 4, 0)
	today := agent.DayStart(now)
	days := []time.Time{today.AddDate(0, 0, -3), today.AddDate(0, 0, -2), today.AddDate(0, 0, -1), today}
	months := []time.Time{agent.MonthStart(now).AddDate(0, -1, 0), agent.MonthStart(now)}
	until := today.AddDate(0, 0, 1)

	byDay, err := store.SpendByPeriod(ctx, days, until)
	if err != nil {
		t.Fatal(err)
	}
	byMonth, err := store.SpendByPeriod(ctx, months, until)
	if err != nil {
		t.Fatal(err)
	}

	wantDays := []agent.PeriodSpend{
		{Start: days[0], Spend: agent.Spend{Calls: 2, Cost: 30}},
		{Start: days[1], Spend: agent.Spend{Calls: 2, Unpriced: 1, Cost: 100}},
		{Start: days[3], Spend: agent.Spend{Calls: 2, Cost: 600}},
	}
	if !reflect.DeepEqual(byDay, wantDays) {
		t.Fatalf("by day =\n%+v\nwant\n%+v", byDay, wantDays)
	}
	wantMonths := []agent.PeriodSpend{
		{Start: months[0], Spend: agent.Spend{Calls: 3, Cost: 31}},
		{Start: months[1], Spend: agent.Spend{Calls: 4, Unpriced: 1, Cost: 700}},
	}
	if !reflect.DeepEqual(byMonth, wantMonths) {
		t.Fatalf("by month =\n%+v\nwant\n%+v", byMonth, wantMonths)
	}
}

func TestSpentCountsOnlyPricedCallsSinceTheGivenTimeAndSpentByOnlyThatRequester(t *testing.T) {
	ctx := context.Background()
	store := NewUsageLog(newPlatformDatabase(t))
	since := time.Date(2026, 12, 8, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	records := []port.UsageRecord{
		{RequesterID: "user-a", Cost: 100, Priced: true, StartedAt: since.Add(-time.Second)},
		{RequesterID: "user-a", Cost: 200, Priced: true, StartedAt: since},
		{RequesterID: "user-a", StartedAt: since.Add(time.Minute)},
		{RequesterID: "user-b", Cost: 50, Priced: true, StartedAt: since.Add(time.Hour)},
	}
	for _, r := range records {
		r.Workspace, r.ProviderID, r.Protocol, r.Model, r.Purpose = plugin.Workspace{Kind: plugin.Group, ID: "g"}, 1, agent.Anthropic, "m", port.PurposeReply
		if err := store.RecordUsage(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	everyone, err := store.Spent(ctx, since)
	if err != nil {
		t.Fatal(err)
	}
	userA, err := store.SpentBy(ctx, since, "user-a")
	if err != nil {
		t.Fatal(err)
	}

	if everyone != 250 || userA != 200 {
		t.Fatalf("Spent = %d, SpentBy user-a = %d, want 250 and 200", everyone, userA)
	}
}

func TestToolCallsCountsOnlyThatRequestersPaidCallsOfThatToolSinceTheGivenTime(t *testing.T) {
	ctx := context.Background()
	store := NewUsageLog(newPlatformDatabase(t))
	since := time.Date(2026, 12, 8, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	for _, r := range []port.UsageRecord{
		{RequesterID: "user-a", Model: "generate_image", Purpose: port.PurposeTool, StartedAt: since.Add(-time.Second)},
		{RequesterID: "user-a", Model: "generate_image", Purpose: port.PurposeTool, StartedAt: since},
		{RequesterID: "user-a", Model: "web_search", Purpose: port.PurposeTool, StartedAt: since},
		{RequesterID: "user-a", Model: "generate_image", Purpose: port.PurposeReply, StartedAt: since},
		{RequesterID: "user-b", Model: "generate_image", Purpose: port.PurposeTool, StartedAt: since},
	} {
		r.Workspace, r.Cost, r.Priced = plugin.Workspace{Kind: plugin.Group, ID: "g"}, 100, true
		if err := store.RecordUsage(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	n, err := store.ToolCalls(ctx, since, "user-a", "generate_image")

	if err != nil || n != 1 {
		t.Fatalf("ToolCalls = %d, %v, want only the one call user-a made of generate_image since then", n, err)
	}
}
