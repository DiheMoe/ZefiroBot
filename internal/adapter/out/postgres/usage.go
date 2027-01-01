package postgres

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type UsageLog struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func NewUsageLog(pool *pgxpool.Pool) *UsageLog {
	return &UsageLog{pool: pool, q: query.New(pool)}
}

func (u *UsageLog) RecordUsage(ctx context.Context, r port.UsageRecord) error {
	var cost *int64
	if r.Priced {
		c := int64(r.Cost)
		cost = &c
	}
	err := u.q.InsertUsage(ctx, query.InsertUsageParams{
		WorkspaceKind:      string(r.Workspace.Kind),
		WorkspaceID:        r.Workspace.ID,
		OpenID:             r.RequesterID,
		ProviderID:         r.ProviderID,
		Protocol:           string(r.Protocol),
		Model:              r.Model,
		Purpose:            r.Purpose,
		InputTokens:        r.Usage.Input,
		OutputTokens:       r.Usage.Output,
		CacheReadTokens:    r.Usage.CacheRead,
		CacheWriteTokens:   r.Usage.CacheWrite,
		CacheWrite1hTokens: r.Usage.CacheWrite1h,
		UsageIncomplete:    r.UsageIncomplete,
		CostMicroUsd:       cost,
		StartedAt:          r.StartedAt,
	})
	if err != nil {
		return fmt.Errorf("记录用量：%w", err)
	}
	return nil
}

func (u *UsageLog) UnpricedModels(ctx context.Context) ([]port.UnpricedModel, error) {
	rows, err := u.q.UnpricedModels(ctx)
	if err != nil {
		return nil, fmt.Errorf("列出有未定价调用的模型：%w", err)
	}
	models := make([]port.UnpricedModel, len(rows))
	for i, r := range rows {
		models[i] = port.UnpricedModel{ProviderID: r.ProviderID, Protocol: agent.Protocol(r.Protocol), Model: r.Model}
	}
	return models, nil
}

func (u *UsageLog) UnpricedCalls(ctx context.Context, m port.UnpricedModel) ([]port.UnpricedCall, error) {
	rows, err := u.q.UnpricedCalls(ctx, query.UnpricedCallsParams{ProviderID: m.ProviderID, Protocol: string(m.Protocol), Model: m.Model})
	if err != nil {
		return nil, fmt.Errorf("列出未定价的调用：%w", err)
	}
	calls := make([]port.UnpricedCall, len(rows))
	for i, r := range rows {
		calls[i] = port.UnpricedCall{
			ID: r.ID,
			Usage: agent.Usage{
				Input:        r.InputTokens,
				Output:       r.OutputTokens,
				CacheRead:    r.CacheReadTokens,
				CacheWrite:   r.CacheWriteTokens,
				CacheWrite1h: r.CacheWrite1hTokens,
			},
		}
	}
	return calls, nil
}

// 批量语句不能留在隐式事务里，隐式事务在 Close 时才提交，而 sqlc 生成的批量代码丢掉了 Close 的错误。
// 行锁到提交才放开，所以按 ID 的顺序更新，两个副本同时补时才不会各锁住一部分再互相等。
func (u *UsageLog) FillCosts(ctx context.Context, costs []port.CallCost) ([]port.CallCost, error) {
	params := make([]query.FillCostParams, len(costs))
	for i, c := range costs {
		params[i] = query.FillCostParams{ID: c.ID, CostMicroUsd: int64(c.Cost)}
	}
	slices.SortFunc(params, func(x, y query.FillCostParams) int { return cmp.Compare(x.ID, y.ID) })
	var filled []port.CallCost
	err := inTx(ctx, u.pool, func(q *query.Queries) error {
		var failed error
		q.FillCost(ctx, params).Query(func(i int, ids []int64, err error) {
			if failed == nil {
				failed = err
			}
			if len(ids) > 0 {
				filled = append(filled, port.CallCost{ID: params[i].ID, Cost: agent.MicroUSD(params[i].CostMicroUsd)})
			}
		})
		return failed
	})
	if err != nil {
		return nil, fmt.Errorf("补上调用的花费：%w", err)
	}
	return filled, nil
}

func (u *UsageLog) SumUsage(ctx context.Context, since, until time.Time) (agent.UsageSummary, error) {
	models, err := u.q.UsageByModel(ctx, query.UsageByModelParams{Since: since, Until: until})
	if err != nil {
		return agent.UsageSummary{}, fmt.Errorf("按模型汇总用量：%w", err)
	}
	requesters, err := u.q.SpendByRequester(ctx, query.SpendByRequesterParams{Since: since, Until: until})
	if err != nil {
		return agent.UsageSummary{}, fmt.Errorf("按发起人汇总花费：%w", err)
	}
	workspaces, err := u.q.SpendByWorkspace(ctx, query.SpendByWorkspaceParams{Since: since, Until: until})
	if err != nil {
		return agent.UsageSummary{}, fmt.Errorf("按工作区汇总花费：%w", err)
	}
	sum := agent.UsageSummary{
		Models:     make([]agent.ModelUsage, len(models)),
		Requesters: make([]agent.RequesterSpend, len(requesters)),
		Workspaces: make([]agent.WorkspaceSpend, len(workspaces)),
	}
	for i, r := range models {
		spend := spendOf(r.Requests, r.Unpriced, r.CostMicroUsd)
		sum.Models[i] = agent.ModelUsage{
			Model: r.Model,
			Usage: agent.Usage{
				Input:        r.InputTokens,
				Output:       r.OutputTokens,
				CacheRead:    r.CacheReadTokens,
				CacheWrite:   r.CacheWriteTokens,
				CacheWrite1h: r.CacheWrite1hTokens,
			},
			Spend: spend,
		}
		sum.Calls += spend.Calls
		sum.Unpriced += spend.Unpriced
		sum.Cost += spend.Cost
		sum.Incomplete += r.Incomplete
	}
	for i, r := range requesters {
		sum.Requesters[i] = agent.RequesterSpend{RequesterID: r.OpenID, Private: r.Private, Spend: spendOf(r.Requests, r.Unpriced, r.CostMicroUsd)}
	}
	for i, r := range workspaces {
		workspace := plugin.Workspace{Kind: plugin.WorkspaceKind(r.WorkspaceKind), ID: r.WorkspaceID}
		sum.Workspaces[i] = agent.WorkspaceSpend{Workspace: workspace, Spend: spendOf(r.Requests, r.Unpriced, r.CostMicroUsd)}
	}
	return sum, nil
}

func (u *UsageLog) SpendByPeriod(ctx context.Context, starts []time.Time, until time.Time) ([]agent.PeriodSpend, error) {
	rows, err := u.q.SpendByPeriod(ctx, query.SpendByPeriodParams{Starts: starts, Until: until})
	if err != nil {
		return nil, fmt.Errorf("按时间段汇总花费：%w", err)
	}
	periods := make([]agent.PeriodSpend, len(rows))
	for i, r := range rows {
		periods[i] = agent.PeriodSpend{Start: starts[r.Period-1], Spend: spendOf(r.Requests, r.Unpriced, r.CostMicroUsd)}
	}
	return periods, nil
}

func (u *UsageLog) Spent(ctx context.Context, since time.Time) (agent.MicroUSD, error) {
	cost, err := u.q.Spent(ctx, since)
	if err != nil {
		return 0, fmt.Errorf("汇总花费：%w", err)
	}
	return agent.MicroUSD(cost), nil
}

func (u *UsageLog) SpentBy(ctx context.Context, since time.Time, requesterID string) (agent.MicroUSD, error) {
	cost, err := u.q.SpentBy(ctx, query.SpentByParams{StartedAt: since, OpenID: requesterID})
	if err != nil {
		return 0, fmt.Errorf("汇总一个人的花费：%w", err)
	}
	return agent.MicroUSD(cost), nil
}

func (u *UsageLog) ToolCalls(ctx context.Context, since time.Time, requesterID, tool string) (int64, error) {
	n, err := u.q.CountCalls(ctx, query.CountCallsParams{StartedAt: since, OpenID: requesterID, Purpose: port.PurposeTool, Model: tool})
	if err != nil {
		return 0, fmt.Errorf("统计一个人调用工具的次数：%w", err)
	}
	return n, nil
}

func spendOf(calls, unpriced, cost int64) agent.Spend {
	return agent.Spend{Calls: calls, Unpriced: unpriced, Cost: agent.MicroUSD(cost)}
}
