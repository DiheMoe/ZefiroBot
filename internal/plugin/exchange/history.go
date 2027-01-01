package exchange

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const (
	// 所有查询一起最多同时向数据源要这么多天的历史数据。
	historyFetchers = 6
	// 一次走势最多花这么久补数据，没补上的日子在回复里列出来，下次再取。
	historyTimeout = time.Minute
)

var errWrongDay = errors.New("数据源返回的日期和要的不一样")

// history 只在走势要用时补下载缺的日子，取到的快照按日期存进 Snapshots，失败和日期不对的不存，下次要用时再取。
// 同一天正在下载时，别的查询等这次的结果，不重复下载。
type history struct {
	snapshots Snapshots
	source    Source
	logger    *slog.Logger
	slots     chan struct{}

	mu      sync.Mutex
	pending map[string]*download
}

type download struct {
	done     chan struct{}
	snapshot Snapshot
	err      error
}

func newHistory(snapshots Snapshots, source Source, logger *slog.Logger) *history {
	return &history{snapshots: snapshots, source: source, logger: logger, slots: make(chan struct{}, historyFetchers), pending: map[string]*download{}}
}

// 存不下只影响以后少下载一次，不影响这次的回复。
func (h *history) keep(ctx context.Context, s Snapshot) {
	if err := h.snapshots.Save(ctx, s); err != nil {
		h.logger.WarnContext(ctx, "存汇率快照失败", "day", s.day(), "error", err)
	}
}

// fetch 返回的快照和错误与 days 一一对应。
func (h *history) fetch(ctx context.Context, days []time.Time) ([]Snapshot, []error) {
	ctx, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()
	snapshots, errs := make([]Snapshot, len(days)), make([]error, len(days))
	var wg sync.WaitGroup
	for i, day := range days {
		wg.Go(func() { snapshots[i], errs[i] = h.day(ctx, day) })
	}
	wg.Wait()
	return snapshots, errs
}

func (h *history) day(ctx context.Context, day time.Time) (Snapshot, error) {
	key := day.Format(time.DateOnly)
	h.mu.Lock()
	d, waiting := h.pending[key]
	if !waiting {
		d = &download{done: make(chan struct{})}
		h.pending[key] = d
	}
	h.mu.Unlock()
	if waiting {
		select {
		case <-d.done:
			return d.snapshot, d.err
		case <-ctx.Done():
			return Snapshot{}, ctx.Err()
		}
	}
	d.snapshot, d.err = h.download(ctx, day)
	h.mu.Lock()
	delete(h.pending, key)
	h.mu.Unlock()
	close(d.done)
	return d.snapshot, d.err
}

func (h *history) download(ctx context.Context, day time.Time) (Snapshot, error) {
	select {
	case h.slots <- struct{}{}:
	case <-ctx.Done():
		return Snapshot{}, ctx.Err()
	}
	s, err := h.source.Day(ctx, day)
	<-h.slots
	if err != nil {
		return Snapshot{}, err
	}
	if want := day.Format(time.DateOnly); s.day() != want {
		return Snapshot{}, fmt.Errorf("要 %s，返回的是 %s：%w", want, s.day(), errWrongDay)
	}
	h.keep(ctx, s)
	return s, nil
}
