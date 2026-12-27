package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

type JobClaims struct {
	q *query.Queries
}

func NewJobClaims(pool *pgxpool.Pool) *JobClaims {
	return &JobClaims{q: query.New(pool)}
}

func (j *JobClaims) ClaimJob(ctx context.Context, pluginID, job string, every time.Duration) (bool, error) {
	n, err := j.q.ClaimJob(ctx, query.ClaimJobParams{
		PluginID: pluginID,
		Job:      job,
		Every:    interval(every),
	})
	if err != nil {
		return false, fmt.Errorf("认领 %s 的定时工作 %s：%w", pluginID, job, err)
	}
	return n == 1, nil
}

var _ port.JobClaims = (*JobClaims)(nil)
