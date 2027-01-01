package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routeUsage(route, refreshing func(string, endpoint)) {
	route("GET me/usage", h.signedIn(h.inOwnPrivateChat(h.myUsage)))
	route("GET usage", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.usage)))
	route("GET usage/summary", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.usageSummary)))
	route("GET usage/days", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.usageTrend((*llm.SuperUser).UsageByDay, agentrules.LastDays(llm.UsageDays)))))
	route("GET usage/months", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.usageTrend((*llm.SuperUser).UsageByMonth, agentrules.LastMonths(llm.UsageMonths)))))
	route("GET usage/workspaces", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.usageRanking((*llm.SuperUser).UsageByWorkspace))))
	route("GET usage/requesters", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.usageRanking((*llm.SuperUser).UsageByRequester))))
	route("GET budgets", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.budgets)))
	route("PUT budgets/{scope}", h.signedIn(asSuperUser(h, h.LLM.SuperUser, withBody(h.setBudget))))
	route("DELETE budgets/{scope}", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.clearBudget)))
	route("GET prices", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.prices)))
	refreshing("POST prices/refresh", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.refreshPrices)))
	// 模型名里可能有 /，所以 model 匹配路径的剩余部分。
	route("PUT providers/{provider}/prices/{model...}", h.signedIn(asSuperUser(h, h.LLM.SuperUser, withBody(h.setPrice))))
	route("DELETE providers/{provider}/prices/{model...}", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.deletePrice)))
}

func spendOf(s agentrules.Spend) api.Spend {
	return api.Spend{Requests: s.Calls, Unpriced: s.Unpriced, CostMicroUSD: int64(s.Cost)}
}

func microUSD(m *agentrules.MicroUSD) *int64 {
	if m == nil {
		return nil
	}
	return new(int64(*m))
}

func (h *handler) myUsage(w http.ResponseWriter, r *http.Request, _ plugin.Workspace, actor plugin.Actor) error {
	u, err := h.LLM.MyUsage(r.Context(), actor)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.MyUsage{
		TodayMicroUSD:  int64(u.Today),
		MonthMicroUSD:  int64(u.Month),
		BudgetMicroUSD: microUSD(u.Budget),
		LeftMicroUSD:   microUSD(u.Left),
		GlobalUsedUp:   u.GlobalUsedUp,
	})
}

func summaryOf(sum agentrules.UsageSummary) api.UsageSummary {
	out := api.UsageSummary{Spend: spendOf(sum.Spend), Incomplete: sum.Incomplete, Models: make([]api.ModelUsage, len(sum.Models))}
	for i, m := range sum.Models {
		u := m.Usage
		out.Models[i] = api.ModelUsage{
			Model:  m.Model,
			Tokens: api.Tokens{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, CacheWrite1h: u.CacheWrite1h},
			Spend:  spendOf(m.Spend),
		}
	}
	return out
}

func (h *handler) usage(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	report, err := su.Usage(r.Context())
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.UsageOverview{Today: summaryOf(report.Today), Month: summaryOf(report.Month), At: report.At})
}

func usagePeriod(r *http.Request, fallback agentrules.Period) (agentrules.Period, error) {
	q := r.URL.Query()
	if fallback != nil && !q.Has("from") && !q.Has("to") {
		return fallback, nil
	}
	p, err := agentrules.ParseUsagePeriod([]string{q.Get("from"), q.Get("to")})
	if errors.Is(err, agentrules.ErrReversedPeriod) {
		return nil, refusal.New(refusal.Invalid, err.Error())
	}
	if err != nil {
		return nil, refusal.New(refusal.Invalid, "from 和 to 要写成 2026-12-31 这样的日期")
	}
	return p, nil
}

func (h *handler) usageSummary(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	p, err := usagePeriod(r, nil)
	if err != nil {
		return err
	}
	u, err := su.UsageIn(r.Context(), p)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.PeriodUsage{Summary: summaryOf(u.Sum), At: u.At})
}

func (h *handler) usageTrend(view func(*llm.SuperUser, context.Context, agentrules.Period) (llm.UsageTrend, error), fallback agentrules.Period) superUserHandler[*llm.SuperUser] {
	return func(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
		p, err := usagePeriod(r, fallback)
		if err != nil {
			return err
		}
		trend, err := view(su, r.Context(), p)
		if err != nil {
			return err
		}
		out := api.UsageTrend{Periods: make([]api.PeriodSpend, len(trend.Periods)), Total: spendOf(trend.Total), From: trend.Span.From, Until: trend.Span.Until, At: trend.At}
		for i, p := range trend.Periods {
			out.Periods[i] = api.PeriodSpend{Start: p.Start, Spend: spendOf(p.Spend)}
		}
		return reply(w, http.StatusOK, out)
	}
}

func (h *handler) usageRanking(view func(*llm.SuperUser, context.Context, agentrules.Period) (llm.UsageRanking, error)) superUserHandler[*llm.SuperUser] {
	return func(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
		var period agentrules.Period
		switch r.URL.Query().Get("period") {
		case api.PeriodToday:
			period = agentrules.Today
		case "", api.PeriodMonth:
			period = agentrules.ThisMonth
		default:
			return refusal.New(refusal.Invalid, "period 只能是 today 或 month")
		}
		period, err := usagePeriod(r, period)
		if err != nil {
			return err
		}
		ranking, err := view(su, r.Context(), period)
		if err != nil {
			return err
		}
		out := api.UsageRanking{
			Rows:       make([]api.UsageRow, len(ranking.Rows)),
			Others:     spendOf(ranking.Others),
			OtherCount: ranking.OtherCount,
			Total:      spendOf(ranking.Total),
			At:         ranking.At,
		}
		for i, row := range ranking.Rows {
			out.Rows[i] = api.UsageRow{ID: row.ID, Name: row.Name, Avatar: row.Avatar, Private: row.Private, Spend: spendOf(row.Spend)}
		}
		return reply(w, http.StatusOK, out)
	}
}

func (h *handler) budgets(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	report, sel, err := su.Budgets(r.Context())
	if err != nil {
		return err
	}
	reached := 0
	if report.Global != nil {
		reached = agentrules.BudgetPercent(report.Today.Cost, *report.Global)
	}
	return reply(w, http.StatusOK, api.Budgets{
		PersonalMicroUSD:     microUSD(report.Personal),
		GlobalMicroUSD:       microUSD(report.Global),
		Today:                spendOf(report.Today),
		GlobalReachedPercent: reached,
		UnpricedModel:        sel.UnpricedUnderBudget(),
	})
}

func budgetScope(r *http.Request) (global bool, err error) {
	switch r.PathValue("scope") {
	case api.BudgetPersonal:
		return false, nil
	case api.BudgetGlobal:
		return true, nil
	}
	return false, refusal.New(refusal.NotFound, "预算的范围只能是 personal 或 global")
}

func (h *handler) setBudget(w http.ResponseWriter, r *http.Request, su *llm.SuperUser, req api.BudgetLimit) error {
	global, err := budgetScope(r)
	if err != nil {
		return err
	}
	if req.LimitMicroUSD == nil {
		return errMalformed
	}
	_, err = su.SetBudget(r.Context(), global, new(agentrules.MicroUSD(*req.LimitMicroUSD)))
	return done(w, err)
}

func (h *handler) clearBudget(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	global, err := budgetScope(r)
	if err != nil {
		return err
	}
	_, err = su.SetBudget(r.Context(), global, nil)
	return done(w, err)
}

func ratesOf(r agentrules.Rates) api.Rates {
	return api.Rates{
		Input:        r.Input.Decimal(),
		Output:       r.Output.Decimal(),
		CacheRead:    r.CacheRead.Decimal(),
		CacheWrite:   r.CacheWrite.Decimal(),
		CacheWrite1h: r.CacheWrite1h.Decimal(),
	}
}

func (h *handler) prices(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	report, _, err := su.Prices(r.Context())
	if err != nil {
		return err
	}
	out := api.Prices{Manual: make([]api.ManualPrice, len(report.Manual)), CatalogFetchedAt: optionalTime(report.CatalogFetchedAt)}
	for i, p := range report.Manual {
		out.Manual[i] = api.ManualPrice{Provider: p.Provider, Model: p.Model, Rates: ratesOf(p.Rates)}
	}
	return reply(w, http.StatusOK, out)
}

func priceTarget(r *http.Request) (provider, model string, err error) {
	provider, model = r.PathValue("provider"), r.PathValue("model")
	return provider, model, checkText(provider, model)
}

func (h *handler) setPrice(w http.ResponseWriter, r *http.Request, su *llm.SuperUser, req api.Rates) error {
	provider, model, err := priceTarget(r)
	if err != nil {
		return err
	}
	rates, err := agentrules.ParseRates(req.Input, req.Output, req.CacheRead, req.CacheWrite, req.CacheWrite1h)
	if err != nil {
		return err
	}
	filled, ok, err := su.SetPrice(r.Context(), provider, model, rates)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.PriceSaved{Filled: ok, FilledCalls: filled.Calls, FilledMicroUSD: int64(filled.Cost)})
}

func (h *handler) refreshPrices(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	filled, ok, err := su.RefreshCatalog(r.Context())
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.PriceSaved{Filled: ok, FilledCalls: filled.Calls, FilledMicroUSD: int64(filled.Cost)})
}

func (h *handler) deletePrice(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	provider, model, err := priceTarget(r)
	if err != nil {
		return err
	}
	return done(w, su.DeletePrice(r.Context(), provider, model))
}
