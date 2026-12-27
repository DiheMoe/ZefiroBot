package llm

import (
	"context"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type Billing struct {
	Workspace    plugin.Workspace
	RequesterID  string
	GlobalBudget *agentrules.MicroUSD
}

func (s *Service) RecordCall(ctx context.Context, m ResolvedModel, req port.LLMRequest, resp port.LLMResponse, purpose string, started time.Time, b Billing) {
	record := port.UsageRecord{
		Workspace:       b.Workspace,
		RequesterID:     b.RequesterID,
		ProviderID:      m.Provider.ID,
		Protocol:        m.Provider.Protocol,
		Model:           req.Model,
		Purpose:         purpose,
		Usage:           resp.Usage,
		UsageIncomplete: resp.UsageIncomplete,
		StartedAt:       started,
	}
	// 读价格有自己的期限，读得慢或者失败时这次调用记为未定价，用量照样写进去。
	priceCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	price, source, err := s.price(priceCtx, m.Provider, req.Model)
	cancel()
	if err != nil {
		s.warn(ctx, b.Workspace, "读取价格失败，这次调用记为未定价", err)
	}
	if source != Unpriced {
		record.Cost, record.Priced = price.Cost(resp.Usage), true
	}
	s.record(ctx, record, b)
}

func (s *Service) RecordToolCost(ctx context.Context, tool string, cost agentrules.MicroUSD, started time.Time, b Billing) {
	s.record(ctx, port.UsageRecord{
		Workspace:   b.Workspace,
		RequesterID: b.RequesterID,
		Model:       tool,
		Purpose:     port.PurposeTool,
		Cost:        cost,
		Priced:      true,
		StartedAt:   started,
	}, b)
}

// 运行被取消或者过了回复期限时，已经产生的用量也要记下来。
func (s *Service) record(ctx context.Context, record port.UsageRecord, b Billing) {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := s.d.Usage.RecordUsage(writeCtx, record); err != nil {
		s.d.Logger.ErrorContext(ctx, "记录用量失败", "workspace_kind", string(b.Workspace.Kind), "workspace_id", b.Workspace.ID, "error", err)
	} else if record.Priced && b.GlobalBudget != nil {
		s.watchGlobalBudget(ctx, b.Workspace, *b.GlobalBudget)
	}
}
