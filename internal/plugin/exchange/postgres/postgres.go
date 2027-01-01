package postgres

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange/postgres/internal/query"
)

//go:embed migrations/*.sql
var Migrations embed.FS

type Snapshots struct {
	q *query.Queries
}

func New(pool *pgxpool.Pool) *Snapshots {
	return &Snapshots{q: query.New(pool)}
}

func (s *Snapshots) Save(ctx context.Context, snapshot exchange.Snapshot) error {
	rates, err := json.Marshal(snapshot.Rates)
	if err != nil {
		return fmt.Errorf("编码 %s 的汇率：%w", snapshot.Date.Format(time.DateOnly), err)
	}
	if err := s.q.SaveDailyRates(ctx, query.SaveDailyRatesParams{Day: snapshot.Date, Rates: rates}); err != nil {
		return fmt.Errorf("保存 %s 的汇率：%w", snapshot.Date.Format(time.DateOnly), err)
	}
	return nil
}

func (s *Snapshots) Between(ctx context.Context, since, until time.Time, codes []string) ([]exchange.Snapshot, error) {
	rows, err := s.q.DailyRates(ctx, query.DailyRatesParams{Codes: codes, Since: since, Until: until})
	if err != nil {
		return nil, fmt.Errorf("读取存着的汇率：%w", err)
	}
	snapshots := make([]exchange.Snapshot, len(rows))
	for i, row := range rows {
		day := row.Day.Format(time.DateOnly)
		var rates map[string]json.Number
		if err := json.Unmarshal([]byte(row.Rates), &rates); err != nil {
			return nil, fmt.Errorf("解析存着的 %s 的汇率：%w", day, err)
		}
		if snapshots[i], err = exchange.NewSnapshot(day, rates); err != nil {
			return nil, fmt.Errorf("存着的汇率有误：%w", err)
		}
	}
	return snapshots, nil
}
