package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
)

type Providers struct {
	q   *query.Queries
	box *encryption.Box
}

func NewProviders(pool *pgxpool.Pool, box *encryption.Box) *Providers {
	return &Providers{q: query.New(pool), box: box}
}

func (p *Providers) Providers(ctx context.Context) ([]port.Provider, error) {
	rows, err := p.q.ListProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取服务商：%w", err)
	}
	out := make([]port.Provider, 0, len(rows))
	for _, r := range rows {
		out = append(out, p.open(r.ID, r.Name, r.Protocol, r.BaseUrl, r.ApiKey, r.ApiKeyLast4))
	}
	return out, nil
}

func (p *Providers) Provider(ctx context.Context, id int64) (port.Provider, error) {
	r, err := p.q.ProviderByID(ctx, id)
	if err != nil {
		return port.Provider{}, mapNotFound(err, "读取服务商")
	}
	return p.open(r.ID, r.Name, r.Protocol, r.BaseUrl, r.ApiKey, r.ApiKeyLast4), nil
}

func (p *Providers) ProviderByName(ctx context.Context, name string) (port.Provider, error) {
	r, err := p.q.ProviderByName(ctx, name)
	if err != nil {
		return port.Provider{}, mapNotFound(err, "读取服务商")
	}
	return p.open(r.ID, r.Name, r.Protocol, r.BaseUrl, r.ApiKey, r.ApiKeyLast4), nil
}

func (p *Providers) AddProvider(ctx context.Context, provider port.Provider, at time.Time) error {
	n, err := p.q.InsertProvider(ctx, query.InsertProviderParams{
		Name:        provider.Name,
		Protocol:    string(provider.Protocol),
		BaseUrl:     provider.BaseURL,
		ApiKey:      p.box.Seal([]byte(provider.APIKey), []byte(provider.Name)),
		ApiKeyLast4: last4(provider.APIKey),
		At:          at,
	})
	return changedOrConflict(n, err, "添加服务商")
}

func (p *Providers) UpdateProvider(ctx context.Context, name, baseURL, key string, at time.Time) error {
	n, err := p.q.UpdateProvider(ctx, query.UpdateProviderParams{
		BaseUrl:     nonZero(baseURL),
		ApiKey:      p.box.Seal([]byte(key), []byte(name)),
		ApiKeyLast4: last4(key),
		At:          at,
		Name:        name,
	})
	return changedOrNotFound(n, err, "修改服务商")
}

func (p *Providers) DeleteProvider(ctx context.Context, name string) error {
	n, err := p.q.DeleteProvider(ctx, name)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation {
		return port.ErrConflict
	}
	return changedOrNotFound(n, err, "删除服务商")
}

// 附加数据是服务商的名字，这样把一行的密文挪到另一行时解密会失败。
func (p *Providers) open(id int64, name, protocol, baseURL string, sealed []byte, keyLast4 string) port.Provider {
	provider := port.Provider{ID: id, Name: name, Protocol: agent.Protocol(protocol), BaseURL: baseURL, KeyLast4: keyLast4}
	if key, err := p.box.Open(sealed, []byte(name)); err != nil {
		provider.KeyUnreadable = true
	} else {
		provider.APIKey = string(key)
	}
	return provider
}

func last4(key string) string {
	return key[max(len(key)-4, 0):]
}
