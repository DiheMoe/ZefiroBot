package llm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

const (
	catalogMaxAge  = 24 * time.Hour
	refreshTimeout = 2 * time.Minute
)

type PriceSource int

const (
	Unpriced PriceSource = iota
	PricedManually
	PricedByCatalog
	// PriceUnchecked 表示没有去查价格，不表示没有价格，见 MaxPricedModels。
	PriceUnchecked
)

func (s PriceSource) Priced() bool {
	return s == PricedManually || s == PricedByCatalog
}

// 模型目录里是官方接口的价格，按协议查找。
// 中转站的价格不同时，由超级用户按服务商手动设置。
func (s *Service) price(ctx context.Context, p port.Provider, model string) (agentrules.Price, PriceSource, error) {
	rates, err := s.d.Prices.ManualPrice(ctx, p.ID, model)
	if err == nil {
		return agentrules.Price{Rates: rates}, PricedManually, nil
	}
	if !errors.Is(err, port.ErrNotFound) {
		return agentrules.Price{}, Unpriced, err
	}
	m, err := s.d.Catalog.CatalogModel(ctx, p.Protocol, model)
	switch {
	case err == nil:
		return m.Price, PricedByCatalog, nil
	case errors.Is(err, port.ErrNotFound):
		return agentrules.Price{}, Unpriced, nil
	}
	return agentrules.Price{}, Unpriced, err
}

func (s *Service) RefreshCatalog(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	fetchedAt, err := s.d.Catalog.CatalogFetchedAt(ctx)
	switch {
	case err == nil && time.Since(fetchedAt) < catalogMaxAge:
		return nil
	case err != nil && !errors.Is(err, port.ErrNotFound):
		return fmt.Errorf("读取模型目录的更新时间：%w", err)
	}
	models, err := s.fetchCatalog(ctx)
	if err != nil {
		return fmt.Errorf("拉取模型目录：%w", err)
	}
	if err := s.d.Catalog.ReplaceCatalog(ctx, models, time.Now()); err != nil {
		return fmt.Errorf("保存模型目录：%w", err)
	}
	s.d.Logger.InfoContext(ctx, "已更新模型目录", "models", len(models))
	filled, err := s.fillCosts(ctx)
	if err != nil {
		return fmt.Errorf("补上之前未定价的调用的花费，下次更新模型目录以后再补：%w", err)
	}
	if filled.Calls > 0 {
		s.d.Logger.InfoContext(ctx, "已补上之前未定价的调用的花费", "calls", filled.Calls, "cost_micro_usd", int64(filled.Cost))
	}
	return nil
}

// 空的目录会清空原来的价格，所有调用都变成未定价，所以按失败处理。
func (s *Service) fetchCatalog(ctx context.Context) ([]port.CatalogModel, error) {
	models, err := s.d.CatalogSource.FetchCatalog(ctx)
	if err == nil && len(models) == 0 {
		err = errors.New("没有一个可用的价格")
	}
	return models, err
}

type FilledCosts struct {
	Calls int
	Cost  agentrules.MicroUSD
}

// 改了或者删了价格时，已经有花费的调用不重算，它们的花费按写下时的价格算。
func (s *Service) fillCosts(ctx context.Context) (FilledCosts, error) {
	models, err := s.d.Usage.UnpricedModels(ctx)
	if err != nil {
		return FilledCosts{}, err
	}
	var costs []port.CallCost
	for _, m := range models {
		price, source, err := s.price(ctx, port.Provider{ID: m.ProviderID, Protocol: m.Protocol}, m.Model)
		if err != nil {
			return FilledCosts{}, err
		}
		if source == Unpriced {
			continue
		}
		calls, err := s.d.Usage.UnpricedCalls(ctx, m)
		if err != nil {
			return FilledCosts{}, err
		}
		for _, c := range calls {
			costs = append(costs, port.CallCost{ID: c.ID, Cost: price.Cost(c.Usage)})
		}
	}
	if len(costs) == 0 {
		return FilledCosts{}, nil
	}
	written, err := s.d.Usage.FillCosts(ctx, costs)
	if err != nil {
		return FilledCosts{}, err
	}
	filled := FilledCosts{Calls: len(written)}
	for _, c := range written {
		filled.Cost += c.Cost
	}
	return filled, nil
}
