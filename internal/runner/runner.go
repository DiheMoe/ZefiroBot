package runner

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Repos 的值是仓库的 git 目录，不是工作树。
type Config struct {
	ID          string
	Version     string
	Repos       map[string]string
	DataDir     string
	Concurrency int
	IdleTimeout time.Duration
	MaxDuration time.Duration
}

type Runner struct {
	cfg         Config
	mainProgram MainProgram
	codingAgent CodingAgent
	sandboxes   Sandboxes
	log         *slog.Logger

	// busy 是占着名额的任务数，等超级用户回答的任务不占。
	// 收到回答的任务马上接着跑，所以它可能暂时超过 Concurrency。
	busy atomic.Int32

	mu          sync.Mutex
	pausedUntil time.Time
	inUse       map[int64]int
}

func New(cfg Config, api MainProgram, agent CodingAgent, sandboxes Sandboxes, logger *slog.Logger) *Runner {
	return &Runner{cfg: cfg, mainProgram: api, codingAgent: agent, sandboxes: sandboxes, log: logger, inUse: map[int64]int{}}
}

const (
	quotaPause    = 10 * time.Minute
	maxQuotaPause = 7 * 24 * time.Hour
)

// 最长只等 maxQuotaPause，因为恢复时间来自编码代理的输出，可能是伪造的。
func (r *Runner) pause(until time.Time) {
	now := time.Now()
	if until.IsZero() {
		until = now.Add(quotaPause)
	}
	if latest := now.Add(maxQuotaPause); until.After(latest) {
		until = latest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if until.After(r.pausedUntil) {
		r.pausedUntil = until
		r.log.Warn("编码代理的额度用完了，暂停领任务", "until", until)
	}
}

func (r *Runner) paused() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.pausedUntil.IsZero():
		return false
	case time.Now().Before(r.pausedUntil):
		return true
	}
	r.pausedUntil = time.Time{}
	r.log.Info("暂停结束，恢复领任务")
	return false
}
