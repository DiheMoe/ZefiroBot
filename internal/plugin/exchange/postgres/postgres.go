package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange/postgres/internal/query"
)

//go:embed migrations/*.sql
var Migrations embed.FS

type Rates struct {
	q *query.Queries
}

func New(pool *pgxpool.Pool) *Rates {
	return &Rates{q: query.New(pool)}
}

func (r *Rates) Save(ctx context.Context, rates []exchange.Rate) (int, error) {
	var p query.SaveRatesParams
	for _, rate := range rates {
		p.Codes = append(p.Codes, rate.Code)
		p.PublishedAt = append(p.PublishedAt, rate.PublishedAt)
		p.Buying = append(p.Buying, text(rate.Prices[0]))
		p.CashBuying = append(p.CashBuying, text(rate.Prices[1]))
		p.Selling = append(p.Selling, text(rate.Prices[2]))
		p.CashSelling = append(p.CashSelling, text(rate.Prices[3]))
		p.Middle = append(p.Middle, text(rate.Prices[4]))
	}
	n, err := r.q.SaveRates(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("保存牌价：%w", err)
	}
	return int(n), nil
}

func text(d *exchange.Decimal) string {
	if d == nil {
		return ""
	}
	return d.String()
}

func (r *Rates) Latest(ctx context.Context, code string) (exchange.Rate, bool, error) {
	row, err := r.q.LatestRate(ctx, code)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return exchange.Rate{}, false, nil
	case err != nil:
		return exchange.Rate{}, false, fmt.Errorf("读取 %s 最新的牌价：%w", code, err)
	}
	rate := exchange.Rate{Code: code, PublishedAt: row.PublishedAt}
	for i, s := range []string{row.Buying, row.CashBuying, row.Selling, row.CashSelling, row.Middle} {
		if s == "" {
			continue
		}
		d, err := decimal(code, s)
		if err != nil {
			return exchange.Rate{}, false, err
		}
		rate.Prices[i] = &d
	}
	return rate, true, nil
}

func (r *Rates) Middles(ctx context.Context, code string, since time.Time) ([]exchange.Point, error) {
	rows, err := r.q.Middles(ctx, query.MiddlesParams{Code: code, Since: since})
	if err != nil {
		return nil, fmt.Errorf("读取 %s 的中行折算价：%w", code, err)
	}
	points := make([]exchange.Point, len(rows))
	for i, row := range rows {
		middle, err := decimal(code, row.Middle)
		if err != nil {
			return nil, err
		}
		points[i] = exchange.Point{PublishedAt: row.PublishedAt, Middle: middle}
	}
	return points, nil
}

func decimal(code, s string) (exchange.Decimal, error) {
	d, ok := exchange.ParseDecimal(s)
	if !ok {
		return exchange.Decimal{}, fmt.Errorf("存着的 %s 的价 %q 不是能读的数", code, s)
	}
	return d, nil
}
