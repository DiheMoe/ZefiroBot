package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type PluginKeys struct {
	q   *query.Queries
	box *encryption.Box
}

func NewPluginKeys(pool *pgxpool.Pool, box *encryption.Box) *PluginKeys {
	return &PluginKeys{q: query.New(pool), box: box}
}

func (p *PluginKeys) PluginKeys(ctx context.Context, pluginID string) ([]port.PluginKey, error) {
	rows, err := p.q.ListPluginKeys(ctx, pluginID)
	if err != nil {
		return nil, fmt.Errorf("读取插件的 key：%w", err)
	}
	keys := make([]port.PluginKey, len(rows))
	for i, r := range rows {
		keys[i] = port.PluginKey{APIKey: plugin.APIKey{ID: r.ID, RefusedAt: deref(r.RefusedAt)}, Last4: r.ApiKeyLast4, Remark: r.Remark}
		if secret, err := p.box.Open(r.ApiKey, pluginKeyData(pluginID)); err != nil {
			keys[i].Unreadable = true
		} else {
			keys[i].Secret = string(secret)
		}
	}
	return keys, nil
}

func (p *PluginKeys) AddPluginKey(ctx context.Context, pluginID, secret, remark string) error {
	err := p.q.AddPluginKey(ctx, query.AddPluginKeyParams{
		Plugin:      pluginID,
		ApiKey:      p.box.Seal([]byte(secret), pluginKeyData(pluginID)),
		ApiKeyLast4: last4(secret),
		Remark:      remark,
	})
	if err != nil {
		return fmt.Errorf("保存插件的 key：%w", err)
	}
	return nil
}

func (p *PluginKeys) UpdatePluginKey(ctx context.Context, pluginID string, id int64, secret, remark string) error {
	if secret == "" {
		n, err := p.q.SetPluginKeyRemark(ctx, query.SetPluginKeyRemarkParams{Plugin: pluginID, ID: id, Remark: remark})
		return changedOrNotFound(n, err, "修改插件的 key 的备注")
	}
	n, err := p.q.ReplacePluginKey(ctx, query.ReplacePluginKeyParams{
		Plugin:      pluginID,
		ID:          id,
		ApiKey:      p.box.Seal([]byte(secret), pluginKeyData(pluginID)),
		ApiKeyLast4: last4(secret),
		Remark:      remark,
	})
	return changedOrNotFound(n, err, "更换插件的 key")
}

func (p *PluginKeys) DeletePluginKey(ctx context.Context, pluginID string, id int64) error {
	n, err := p.q.DeletePluginKey(ctx, query.DeletePluginKeyParams{Plugin: pluginID, ID: id})
	return changedOrNotFound(n, err, "删除插件的 key")
}

func (p *PluginKeys) SetPluginKeyRefused(ctx context.Context, pluginID string, key plugin.APIKey) error {
	err := p.q.SetPluginKeyRefused(ctx, query.SetPluginKeyRefusedParams{
		Plugin:    pluginID,
		ID:        key.ID,
		RefusedAt: nonZero(key.RefusedAt),
	})
	if err != nil {
		return fmt.Errorf("记下插件的 key 能不能用：%w", err)
	}
	return nil
}

// 这样把密文挪到另一个插件的行里就解不开。
func pluginKeyData(pluginID string) []byte {
	return []byte("plugin key\x00" + pluginID)
}
