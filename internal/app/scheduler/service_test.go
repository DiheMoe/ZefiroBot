package scheduler

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type memoryClaims struct {
	mu   sync.Mutex
	next map[string]time.Time
}

func (m *memoryClaims) ClaimJob(_ context.Context, pluginID, job string, every time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := pluginID + "/" + job
	now := time.Now()
	if next, ok := m.next[key]; ok && now.Before(next) {
		return false, nil
	}
	m.next[key] = now.Add(every)
	return true, nil
}

type disabledPlugins map[string]bool

func (d disabledPlugins) DisabledPlugins(context.Context) (map[string]bool, error) {
	return d, nil
}

func TestDueJobsRunOncePerPeriodAcrossReplicasSkipDisabledPluginsAndOutlivePanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var plain, off, panicking atomic.Int32
		job := func(runs *atomic.Int32, panicFirst bool) []plugin.Job {
			return []plugin.Job{{Name: "sync", Every: 30 * time.Minute, Run: func(context.Context) error {
				if runs.Add(1) == 1 && panicFirst {
					panic("插件的 bug")
				}
				return nil
			}}}
		}
		plugins := []plugin.Plugin{
			{Descriptor: plugin.Descriptor{ID: "plain"}, Jobs: job(&plain, false)},
			{Descriptor: plugin.Descriptor{ID: "off"}, Jobs: job(&off, false)},
			{Descriptor: plugin.Descriptor{ID: "panicking"}, Jobs: job(&panicking, true)},
		}
		claims := &memoryClaims{next: map[string]time.Time{}}
		ctx, cancel := context.WithCancel(context.Background())
		var replicas sync.WaitGroup
		for range 2 {
			s := New(Deps{Claims: claims, Disabled: disabledPlugins{"off": true}, Plugins: plugins, Logger: slog.New(slog.DiscardHandler)})
			replicas.Go(func() { s.Run(ctx) })
		}

		time.Sleep(95 * time.Minute)
		cancel()
		replicas.Wait()

		if plain.Load() != 4 || off.Load() != 0 || panicking.Load() != 4 {
			t.Fatalf("runs in 95 minutes: plain %d, off %d, panicking %d, want 4, 0 and 4", plain.Load(), off.Load(), panicking.Load())
		}
	})
}
