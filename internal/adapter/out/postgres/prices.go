package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

type Prices struct {
	q *query.Queries
}

func NewPrices(pool *pgxpool.Pool) *Prices {
	return &Prices{q: query.New(pool)}
}

func (p *Prices) ManualPrice(ctx context.Context, providerID int64, model string) (agent.Rates, error) {
	r, err := p.q.GetManualPrice(ctx, query.GetManualPriceParams{ProviderID: providerID, Model: model})
	if err != nil {
		return agent.Rates{}, mapNotFound(err, "读取价格")
	}
	return ratesOf(r.Input, r.Output, r.CacheRead, r.CacheWrite, r.CacheWrite1h), nil
}

func (p *Prices) ManualPrices(ctx context.Context) ([]port.ModelPrice, error) {
	rows, err := p.q.ListManualPrices(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取价格：%w", err)
	}
	out := make([]port.ModelPrice, len(rows))
	for i, r := range rows {
		out[i] = port.ModelPrice{Provider: r.Provider, Model: r.Model, Rates: ratesOf(r.Input, r.Output, r.CacheRead, r.CacheWrite, r.CacheWrite1h)}
	}
	return out, nil
}

func (p *Prices) SaveManualPrice(ctx context.Context, providerID int64, model string, r agent.Rates, at time.Time) error {
	err := p.q.SaveManualPrice(ctx, query.SaveManualPriceParams{
		ProviderID:   providerID,
		Model:        model,
		Input:        int64(r.Input),
		Output:       int64(r.Output),
		CacheRead:    int64(r.CacheRead),
		CacheWrite:   int64(r.CacheWrite),
		CacheWrite1h: int64(r.CacheWrite1h),
		UpdatedAt:    at,
	})
	if err != nil {
		return fmt.Errorf("保存价格：%w", err)
	}
	return nil
}

func (p *Prices) DeleteManualPrice(ctx context.Context, providerID int64, model string) error {
	n, err := p.q.DeleteManualPrice(ctx, query.DeleteManualPriceParams{ProviderID: providerID, Model: model})
	return changedOrNotFound(n, err, "删除价格")
}

type ModelCatalog struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func NewModelCatalog(pool *pgxpool.Pool) *ModelCatalog {
	return &ModelCatalog{pool: pool, q: query.New(pool)}
}

type storedTier struct {
	Above        int64 `json:"above"`
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite   int64 `json:"cache_write"`
	CacheWrite1h int64 `json:"cache_write_1h"`
}

func (mc *ModelCatalog) CatalogModel(ctx context.Context, protocol agent.Protocol, model string) (port.CatalogModel, error) {
	r, err := mc.q.GetCatalogModel(ctx, query.GetCatalogModelParams{Protocol: string(protocol), Model: model})
	if err != nil {
		return port.CatalogModel{}, mapNotFound(err, "读取模型目录")
	}
	var stored []storedTier
	if err := json.Unmarshal(r.Tiers, &stored); err != nil {
		return port.CatalogModel{}, fmt.Errorf("解析 %s 的价格档位：%w", model, err)
	}
	m := port.CatalogModel{
		Protocol:      protocol,
		Model:         model,
		Price:         agent.Price{Rates: ratesOf(r.Input, r.Output, r.CacheRead, r.CacheWrite, r.CacheWrite1h)},
		ContextWindow: deref(r.ContextWindow),
		ImageInput:    imageInputOf(r.ImageInput),
	}
	for _, t := range stored {
		tier := agent.Tier{Above: t.Above, Rates: ratesOf(t.Input, t.Output, t.CacheRead, t.CacheWrite, t.CacheWrite1h)}
		if t.Above <= 0 || !inBounds(tier.Rates) {
			return port.CatalogModel{}, fmt.Errorf("%s 的价格档位不合法，门槛 %d", model, t.Above)
		}
		m.Price.Tiers = append(m.Price.Tiers, tier)
	}
	return m, nil
}

func imageInputOf(supported *bool) agent.ImageInput {
	switch {
	case supported == nil:
		return agent.ImagesUnknown
	case *supported:
		return agent.ImagesSupported
	}
	return agent.ImagesUnsupported
}

func supportedOf(i agent.ImageInput) *bool {
	if i == agent.ImagesUnknown {
		return nil
	}
	return new(i == agent.ImagesSupported)
}

// 基本的五项有表的约束，JSON 里的档位没有，超出范围的单价会让 perMillion 溢出。
func inBounds(r agent.Rates) bool {
	for _, v := range []agent.MicroUSD{r.Input, r.Output, r.CacheRead, r.CacheWrite, r.CacheWrite1h} {
		if v < 0 || v > agent.MaxUSD {
			return false
		}
	}
	return true
}

func (mc *ModelCatalog) CatalogFetchedAt(ctx context.Context) (time.Time, error) {
	at, err := mc.q.CatalogFetchedAt(ctx)
	if err != nil {
		return time.Time{}, mapNotFound(err, "读取模型目录的更新时间")
	}
	return at, nil
}

// 要先锁住整张表，否则同时刷新的另一个副本删除时看不到这里刚写入的行，再写入就会和它们冲突。
// 这个锁不挡读。
func (mc *ModelCatalog) ReplaceCatalog(ctx context.Context, models []port.CatalogModel, fetchedAt time.Time) error {
	err := inTx(ctx, mc.pool, func(q *query.Queries) error {
		if err := q.LockCatalog(ctx); err != nil {
			return err
		}
		if err := q.ClearCatalog(ctx); err != nil {
			return err
		}
		for _, m := range models {
			if err := q.InsertCatalogModel(ctx, catalogParams(m, fetchedAt)); err != nil {
				return fmt.Errorf("写入 %s 的 %s：%w", m.Protocol, m.Model, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("换掉模型目录：%w", err)
	}
	return nil
}

func catalogParams(m port.CatalogModel, fetchedAt time.Time) query.InsertCatalogModelParams {
	stored := make([]storedTier, len(m.Price.Tiers))
	for i, t := range m.Price.Tiers {
		stored[i] = storedTier{
			Above:        t.Above,
			Input:        int64(t.Input),
			Output:       int64(t.Output),
			CacheRead:    int64(t.CacheRead),
			CacheWrite:   int64(t.CacheWrite),
			CacheWrite1h: int64(t.CacheWrite1h),
		}
	}
	tiers, _ := json.Marshal(stored)
	r := m.Price.Rates
	return query.InsertCatalogModelParams{
		Protocol:      string(m.Protocol),
		Model:         m.Model,
		Input:         int64(r.Input),
		Output:        int64(r.Output),
		CacheRead:     int64(r.CacheRead),
		CacheWrite:    int64(r.CacheWrite),
		CacheWrite1h:  int64(r.CacheWrite1h),
		Tiers:         tiers,
		ContextWindow: nonZero(m.ContextWindow),
		ImageInput:    supportedOf(m.ImageInput),
		FetchedAt:     fetchedAt,
	}
}

func ratesOf(input, output, cacheRead, cacheWrite, cacheWrite1h int64) agent.Rates {
	return agent.Rates{
		Input:        agent.MicroUSD(input),
		Output:       agent.MicroUSD(output),
		CacheRead:    agent.MicroUSD(cacheRead),
		CacheWrite:   agent.MicroUSD(cacheWrite),
		CacheWrite1h: agent.MicroUSD(cacheWrite1h),
	}
}
