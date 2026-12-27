package postgres

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestExactlyOneOfTwoConcurrentClaimersWinsAJobInEachPeriod(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	claims := NewJobClaims(pool)
	for period := range 20 {
		var wins atomic.Int32
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() {
				<-start
				won, err := claims.ClaimJob(ctx, "exchange", "sync", time.Hour)
				if err != nil {
					t.Error(err)
				}
				if won {
					wins.Add(1)
				}
			})
		}
		close(start)
		wg.Wait()
		if wins.Load() != 1 {
			t.Fatalf("period %d: %d claimers won, want exactly 1", period, wins.Load())
		}
		if won, err := claims.ClaimJob(ctx, "exchange", "sync", time.Hour); err != nil || won {
			t.Fatalf("period %d: a later claim in the same period = %v, %v, want false", period, won, err)
		}
		if _, err := pool.Exec(ctx, "UPDATE platform.plugin_jobs SET next_run_at = now() - interval '1 second'"); err != nil {
			t.Fatal(err)
		}
	}
}
