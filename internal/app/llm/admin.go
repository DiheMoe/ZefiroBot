package llm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const LookupTimeout = 15 * time.Second

// 列模型时只查前 MaxPricedModels 个的价格，因为有的服务商列出几百个模型，逐个查价格会超时。
const MaxPricedModels = 50

type ProviderView struct {
	Name          string
	Protocol      agentrules.Protocol
	BaseURL       string
	KeyLast4      string
	KeyUnreadable bool
	ImageModels   []agentrules.ImageModel
}

type ModelList struct {
	Provider string
	Models   []ListedModel
	Err      error
}

// Price 在 Source 是 Unpriced 或 PriceUnchecked 时没有意义。
// 按提示长度分档的价格只给出最低的那一档。
type ListedModel struct {
	port.ModelInfo
	Price  agentrules.Rates
	Source PriceSource
}

// Verified 为 false 时，换上它的那一次没能向服务商核实，模型名可能写错了。
type ChosenModel struct {
	Provider    string
	Model       string
	Price       agentrules.Price
	PriceSource PriceSource
	Verified    bool
}

// Provider 为空表示没有选默认的画图模型。
type ChosenImageModel struct {
	Provider string
	Model    agentrules.ImageModel
}

// EffectiveEffort 是按主模型的能力调整以后实际发送的档位。
type ModelSelection struct {
	ChosenModel
	Effort          agentrules.Effort
	EffectiveEffort agentrules.Effort
	HasBudget       bool
	Compaction      ChosenModel
	Fallback        ChosenModel
	Image           ChosenImageModel
}

// 未定价的调用不算进预算，所以只在设了预算时才提醒主模型没有价格。
func (s ModelSelection) UnpricedUnderBudget() bool {
	return s.HasBudget && s.Model != "" && s.PriceSource == Unpriced
}

type ModelUse int

const (
	MainModel ModelUse = iota
	CompactionModel
	FallbackModel
)

func (u ModelUse) in(s *port.Settings) *port.ModelSetting {
	switch u {
	case CompactionModel:
		return &s.Compaction
	case FallbackModel:
		return &s.Fallback
	}
	return &s.Main
}

func (u ModelUse) String() string {
	switch u {
	case CompactionModel:
		return "compaction"
	case FallbackModel:
		return "fallback"
	}
	return "main"
}

// PriceReport 的 CatalogFetchedAt 为零值表示模型目录还没有拉取过。
type PriceReport struct {
	Manual           []port.ModelPrice
	CatalogFetchedAt time.Time
}

type UsageReport struct {
	Today agentrules.UsageSummary
	Month agentrules.UsageSummary
	At    time.Time
}

type BudgetReport struct {
	Personal *agentrules.MicroUSD
	Global   *agentrules.MicroUSD
	Today    agentrules.Spend
}

func (su *SuperUser) Providers(ctx context.Context) ([]ProviderView, error) {
	providers, err := su.s.d.Providers.Providers(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]ProviderView, len(providers))
	for i, p := range providers {
		views[i] = ProviderView{Name: p.Name, Protocol: p.Protocol, BaseURL: p.BaseURL, KeyLast4: p.KeyLast4, KeyUnreadable: p.KeyUnreadable, ImageModels: su.s.imageModels(p.Protocol)}
	}
	return views, nil
}

func (su *SuperUser) AddProvider(ctx context.Context, name, protocol, baseURL, key string) error {
	p, ok := agentrules.ParseProtocol(protocol)
	if !ok {
		return ErrUnknownProtocol
	}
	for _, err := range []error{agentrules.CheckProviderName(name), agentrules.CheckBaseURL(baseURL), agentrules.CheckAPIKey(key)} {
		if err != nil {
			return err
		}
	}
	err := su.s.d.Providers.AddProvider(ctx, port.Provider{Name: name, Protocol: p, BaseURL: baseURL, APIKey: key}, time.Now())
	if errors.Is(err, port.ErrConflict) {
		return ErrProviderExists
	}
	if err != nil {
		return err
	}
	su.logChange(ctx, "超级用户添加了服务商", "provider", name)
	return nil
}

// 换地址必须同时给出 key，否则盗用超级用户账号的人能把已经存好的 key 发到自己的服务器上。
func (su *SuperUser) UpdateProvider(ctx context.Context, name, baseURL, key string) error {
	if baseURL != "" {
		if err := agentrules.CheckBaseURL(baseURL); err != nil {
			return err
		}
	}
	if err := agentrules.CheckAPIKey(key); err != nil {
		return err
	}
	err := su.s.d.Providers.UpdateProvider(ctx, name, baseURL, key, time.Now())
	if errors.Is(err, port.ErrNotFound) {
		return ErrNoProvider
	}
	if err != nil {
		return err
	}
	su.logChange(ctx, "超级用户换了服务商的 key", "provider", name, "base_url_set", baseURL != "")
	return nil
}

func (s *Service) providerNamed(ctx context.Context, name string) (port.Provider, error) {
	p, err := s.d.Providers.ProviderByName(ctx, name)
	if errors.Is(err, port.ErrNotFound) {
		return port.Provider{}, ErrNoProvider
	}
	return p, err
}

func (su *SuperUser) DeleteProvider(ctx context.Context, name string) error {
	err := su.s.d.Providers.DeleteProvider(ctx, name)
	switch {
	case errors.Is(err, port.ErrNotFound):
		return ErrNoProvider
	case errors.Is(err, port.ErrConflict):
		return ErrProviderInUse
	case err != nil:
		return err
	}
	su.logChange(ctx, "超级用户删除了服务商", "provider", name)
	return nil
}

func (su *SuperUser) logChange(ctx context.Context, msg string, attrs ...any) {
	su.s.d.Logger.InfoContext(ctx, msg, append([]any{"actor_openid", plugin.ShortID(su.actor.ID)}, attrs...)...)
}

func (su *SuperUser) ProviderNames(ctx context.Context) (map[int64]string, error) {
	providers, err := su.s.d.Providers.Providers(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(providers))
	for _, p := range providers {
		names[p.ID] = p.Name
	}
	return names, nil
}

func (su *SuperUser) Models(ctx context.Context, provider string) ([]ModelList, ModelSelection, error) {
	sel, err := su.Selection(ctx)
	if err != nil {
		return nil, ModelSelection{}, err
	}
	var providers []port.Provider
	if provider == "" {
		providers, err = su.s.d.Providers.Providers(ctx)
	} else {
		var p port.Provider
		p, err = su.s.providerNamed(ctx, provider)
		providers = []port.Provider{p}
	}
	if err != nil {
		return nil, ModelSelection{}, err
	}
	lists := make([]ModelList, len(providers))
	for i, p := range providers {
		lists[i].Provider = p.Name
		ep, err := endpoint(p)
		var llm port.LLM
		if err == nil {
			llm, err = su.s.llm(p.Protocol)
		}
		var models []port.ModelInfo
		if err == nil {
			lookupCtx, cancel := context.WithTimeout(ctx, LookupTimeout)
			models, err = llm.ListModels(lookupCtx, ep)
			cancel()
		}
		if err == nil {
			lists[i].Models, err = su.s.priced(ctx, p, models)
		}
		// 服务商的错误里可能带着 key 或者请求的地址，所以原因只记日志，不交给入口。
		if err != nil && !errors.Is(err, ErrKeyUnreadable) {
			su.s.d.Logger.WarnContext(ctx, "查询模型或价格失败", "provider", p.Name, "error", err)
			err = ErrModelList
		}
		lists[i].Err = err
	}
	return lists, sel, nil
}

func (s *Service) priced(ctx context.Context, p port.Provider, models []port.ModelInfo) ([]ListedModel, error) {
	ctx, cancel := context.WithTimeout(ctx, LookupTimeout)
	defer cancel()
	listed := make([]ListedModel, len(models))
	for i, m := range models {
		listed[i].ModelInfo = m
		if i >= MaxPricedModels {
			listed[i].Source = PriceUnchecked
			continue
		}
		price, source, err := s.price(ctx, p, m.ID)
		if err != nil {
			return nil, err
		}
		listed[i].Price, listed[i].Source = price.Rates, source
	}
	return listed, nil
}

func (su *SuperUser) Selection(ctx context.Context) (ModelSelection, error) {
	settings, err := su.s.d.Settings.Settings(ctx)
	if err != nil {
		return ModelSelection{}, err
	}
	return su.s.selection(ctx, settings)
}

// msg 和 attrs 在设置改好以后就记下，因为之后读选择失败时改动已经生效了。
func (su *SuperUser) updateSelection(ctx context.Context, change func(*port.Settings) error, msg string, attrs ...any) (ModelSelection, error) {
	settings, err := su.s.d.Settings.UpdateSettings(ctx, change)
	if err != nil {
		return ModelSelection{}, err
	}
	su.logChange(ctx, msg, attrs...)
	return su.s.selection(ctx, settings)
}

func (s *Service) selection(ctx context.Context, settings port.Settings) (ModelSelection, error) {
	sel := ModelSelection{
		Effort:          settings.Effort,
		EffectiveEffort: agentrules.ClampEffort(settings.Effort, settings.Main.Efforts),
		HasBudget:       settings.PersonalBudget != nil || settings.GlobalBudget != nil,
	}
	var err error
	if sel.ChosenModel, err = s.chosen(ctx, settings.Main); err != nil {
		return ModelSelection{}, err
	}
	if sel.Compaction, err = s.chosen(ctx, settings.Compaction); err != nil {
		return ModelSelection{}, err
	}
	if sel.Fallback, err = s.chosen(ctx, settings.Fallback); err != nil {
		return ModelSelection{}, err
	}
	if settings.Image.ProviderID != 0 {
		p, err := s.d.Providers.Provider(ctx, settings.Image.ProviderID)
		if err != nil {
			return ModelSelection{}, err
		}
		sel.Image = ChosenImageModel{Provider: p.Name, Model: settings.Image.Model}
	}
	return sel, nil
}

func (s *Service) chosen(ctx context.Context, c port.ModelSetting) (ChosenModel, error) {
	chosen := ChosenModel{Model: c.Model, Verified: c.Verified}
	if c.ProviderID == 0 {
		return chosen, nil
	}
	p, err := s.d.Providers.Provider(ctx, c.ProviderID)
	if err != nil {
		return ChosenModel{}, err
	}
	chosen.Provider = p.Name
	chosen.Price, chosen.PriceSource, err = s.price(ctx, p, c.Model)
	if err != nil {
		return ChosenModel{}, err
	}
	return chosen, nil
}

// 没能向服务商核实这个模型时照样选上它，只是 Verified 为 false，上下文窗口、输出上限和思考档位都记为未知。
func (su *SuperUser) SelectModel(ctx context.Context, use ModelUse, provider, model string) (ModelSelection, error) {
	if err := agentrules.CheckModelName(model); err != nil {
		return ModelSelection{}, err
	}
	p, err := su.s.providerNamed(ctx, provider)
	if err != nil {
		return ModelSelection{}, err
	}
	ep, err := endpoint(p)
	if err != nil {
		return ModelSelection{}, err
	}
	llm, err := su.s.llm(p.Protocol)
	if err != nil {
		return ModelSelection{}, err
	}
	lookupCtx, cancel := context.WithTimeout(ctx, LookupTimeout)
	info, lookupErr := lookUpModel(lookupCtx, llm, ep, model)
	cancel()
	setting := port.ModelSetting{ProviderID: p.ID, Model: model, ContextWindow: info.ContextWindow, MaxOutput: info.MaxOutput, Efforts: info.Efforts, Verified: true}
	if lookupErr != nil {
		su.s.d.Logger.WarnContext(ctx, "没能向服务商核实模型", "provider", p.Name, "model", model, "error", lookupErr)
		setting = port.ModelSetting{ProviderID: p.ID, Model: model}
	}
	return su.updateSelection(ctx, func(settings *port.Settings) error {
		*use.in(settings) = setting
		return nil
	}, "超级用户选了模型", "use", use.String(), "provider", p.Name, "model", model, "verified", lookupErr == nil)
}

// 有的中转站不提供查询单个模型的接口，所以查不到时再从它列出的模型里找这个名字。
func lookUpModel(ctx context.Context, llm port.LLM, ep port.Endpoint, model string) (port.ModelInfo, error) {
	info, err := llm.Model(ctx, ep, model)
	if err == nil {
		return info, nil
	}
	listed, listErr := llm.ListModels(ctx, ep)
	if listErr != nil {
		return port.ModelInfo{}, errors.Join(fmt.Errorf("查询单个模型：%w", err), fmt.Errorf("列出模型：%w", listErr))
	}
	if i := slices.IndexFunc(listed, func(m port.ModelInfo) bool { return m.ID == model }); i >= 0 {
		return listed[i], nil
	}
	return port.ModelInfo{}, fmt.Errorf("查询单个模型：%w，列出的模型里也没有它", err)
}

func (su *SuperUser) ClearModel(ctx context.Context, use ModelUse) (ModelSelection, error) {
	return su.updateSelection(ctx, func(settings *port.Settings) error {
		*use.in(settings) = port.ModelSetting{}
		return nil
	}, "超级用户去掉了模型", "use", use.String())
}

func (su *SuperUser) Prices(ctx context.Context) (PriceReport, ModelSelection, error) {
	sel, err := su.Selection(ctx)
	if err != nil {
		return PriceReport{}, ModelSelection{}, err
	}
	manual, err := su.s.d.Prices.ManualPrices(ctx)
	if err != nil {
		return PriceReport{}, ModelSelection{}, err
	}
	fetchedAt, err := su.s.d.Catalog.CatalogFetchedAt(ctx)
	if err != nil && !errors.Is(err, port.ErrNotFound) {
		return PriceReport{}, ModelSelection{}, err
	}
	return PriceReport{Manual: manual, CatalogFetchedAt: fetchedAt}, sel, nil
}

// SetPrice 补不上之前未定价的调用的花费时，价格照样保存，返回的 bool 为 false。
func (su *SuperUser) SetPrice(ctx context.Context, provider, model string, r agentrules.Rates) (FilledCosts, bool, error) {
	if err := agentrules.CheckModelName(model); err != nil {
		return FilledCosts{}, false, err
	}
	pr, err := su.s.providerNamed(ctx, provider)
	if err != nil {
		return FilledCosts{}, false, err
	}
	if err := su.s.d.Prices.SaveManualPrice(ctx, pr.ID, model, r, time.Now()); err != nil {
		return FilledCosts{}, false, err
	}
	su.logChange(ctx, "超级用户设置了模型的价格", "provider", pr.Name, "model", model, slog.Group("price_per_million_tokens",
		"input", r.Input.Exact(), "output", r.Output.Exact(), "cache_read", r.CacheRead.Exact(), "cache_write", r.CacheWrite.Exact(), "cache_write_1h", r.CacheWrite1h.Exact()))
	filled, ok := su.fillCosts(ctx)
	return filled, ok, nil
}

func (su *SuperUser) RefreshCatalog(ctx context.Context) (FilledCosts, bool, error) {
	models, err := su.s.fetchCatalog(ctx)
	if err != nil {
		su.s.d.Logger.WarnContext(ctx, "拉取模型目录失败", "error", err)
		return FilledCosts{}, false, ErrCatalogFetch
	}
	if err := su.s.d.Catalog.ReplaceCatalog(ctx, models, time.Now()); err != nil {
		return FilledCosts{}, false, err
	}
	su.logChange(ctx, "超级用户更新了模型目录", "models", len(models))
	filled, ok := su.fillCosts(ctx)
	return filled, ok, nil
}

func (su *SuperUser) fillCosts(ctx context.Context) (FilledCosts, bool) {
	filled, err := su.s.fillCosts(ctx)
	if err != nil {
		su.s.d.Logger.WarnContext(ctx, "补上之前未定价的调用的花费失败，下次更新模型目录以后再补", "error", err)
	}
	return filled, err == nil
}

func (su *SuperUser) DeletePrice(ctx context.Context, provider, model string) error {
	p, err := su.s.providerNamed(ctx, provider)
	if err != nil {
		return err
	}
	err = su.s.d.Prices.DeleteManualPrice(ctx, p.ID, model)
	switch {
	case errors.Is(err, port.ErrNotFound):
		return ErrNoPrice
	case err != nil:
		return err
	}
	su.logChange(ctx, "超级用户删除了模型的价格", "provider", p.Name, "model", model)
	return nil
}

func (su *SuperUser) SetEffort(ctx context.Context, e agentrules.Effort) (ModelSelection, error) {
	return su.updateSelection(ctx, func(settings *port.Settings) error {
		settings.Effort = e
		return nil
	}, "超级用户设置了思考档位", "effort", string(e))
}

func (su *SuperUser) Usage(ctx context.Context) (UsageReport, error) {
	now := time.Now()
	day, thisMonth := agentrules.Today(now), agentrules.ThisMonth(now)
	today, err := su.s.d.Usage.SumUsage(ctx, day.From, day.Until)
	if err != nil {
		return UsageReport{}, err
	}
	month, err := su.s.d.Usage.SumUsage(ctx, thisMonth.From, thisMonth.Until)
	if err != nil {
		return UsageReport{}, err
	}
	return UsageReport{Today: today, Month: month, At: now}, nil
}

func (su *SuperUser) Budgets(ctx context.Context) (BudgetReport, ModelSelection, error) {
	settings, err := su.s.d.Settings.Settings(ctx)
	if err != nil {
		return BudgetReport{}, ModelSelection{}, err
	}
	day := agentrules.Today(time.Now())
	today, err := su.s.d.Usage.SumUsage(ctx, day.From, day.Until)
	if err != nil {
		return BudgetReport{}, ModelSelection{}, err
	}
	sel, err := su.s.selection(ctx, settings)
	if err != nil {
		return BudgetReport{}, ModelSelection{}, err
	}
	return BudgetReport{Personal: settings.PersonalBudget, Global: settings.GlobalBudget, Today: today.Spend}, sel, nil
}

func (su *SuperUser) SetBudget(ctx context.Context, global bool, limit *agentrules.MicroUSD) (ModelSelection, error) {
	if err := agentrules.CheckBudget(limit); err != nil {
		return ModelSelection{}, err
	}
	scope, daily := "personal", "unlimited"
	if global {
		scope = "global"
	}
	if limit != nil {
		daily = limit.Exact()
	}
	return su.updateSelection(ctx, func(settings *port.Settings) error {
		if global {
			settings.GlobalBudget = limit
		} else {
			settings.PersonalBudget = limit
		}
		return nil
	}, "超级用户设置了每日预算", "scope", scope, "limit", daily)
}
