package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
)

type ToolKeys struct {
	q   *query.Queries
	box *encryption.Box
}

func NewToolKeys(pool *pgxpool.Pool, box *encryption.Box) *ToolKeys {
	return &ToolKeys{q: query.New(pool), box: box}
}

func (t *ToolKeys) ToolKeys(ctx context.Context) ([]port.ToolKey, error) {
	rows, err := t.q.ListToolKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取工具的 key：%w", err)
	}
	out := make([]port.ToolKey, len(rows))
	for i, r := range rows {
		out[i] = port.ToolKey{Tool: r.Tool, Service: r.Service, KeyLast4: r.ApiKeyLast4}
		if key, err := t.box.Open(r.ApiKey, toolKeyData(r.Tool)); err != nil {
			out[i].KeyUnreadable = true
		} else {
			out[i].APIKey = string(key)
		}
	}
	return out, nil
}

func (t *ToolKeys) SaveToolKey(ctx context.Context, tool, service, key string) error {
	err := t.q.SaveToolKey(ctx, query.SaveToolKeyParams{
		Tool:        tool,
		Service:     service,
		ApiKey:      t.box.Seal([]byte(key), toolKeyData(tool)),
		ApiKeyLast4: last4(key),
	})
	if err != nil {
		return fmt.Errorf("保存工具的 key：%w", err)
	}
	return nil
}

func (t *ToolKeys) DeleteToolKey(ctx context.Context, tool string) error {
	n, err := t.q.DeleteToolKey(ctx, tool)
	return changedOrNotFound(n, err, "删除工具的 key")
}

// 附加数据里有工具的名字，这样把密文挪到另一个工具的行里就解不开。
func toolKeyData(tool string) []byte {
	return []byte("tool key\x00" + tool)
}
