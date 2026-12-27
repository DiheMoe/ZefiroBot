package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	pollEvery    = time.Minute
	claimTimeout = 10 * time.Second
)

type Deps struct {
	Claims       port.JobClaims
	Disabled     port.DisabledPlugins
	Plugins      []plugin.Plugin
	PlatformJobs []plugin.Job
	Logger       *slog.Logger
}

type Service struct {
	d Deps
}

func New(d Deps) *Service {
	check(accessrules.PlatformID, d.PlatformJobs)
	for _, p := range d.Plugins {
		check(p.Descriptor.ID, p.Jobs)
	}
	return &Service{d: d}
}

func check(pluginID string, jobs []plugin.Job) {
	seen := map[string]bool{}
	for _, j := range jobs {
		if j.Name == "" || seen[j.Name] || j.Every <= 0 || j.Run == nil {
			panic(fmt.Sprintf("%s 的定时工作 %q 不合法：名字不能为空也不能重复，周期要大于 0，要有 Run", pluginID, j.Name))
		}
		seen[j.Name] = true
	}
}

func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	start := func(pluginID string, jobs []plugin.Job) {
		for _, j := range jobs {
			wg.Go(func() {
				for {
					s.runIfDue(ctx, pluginID, j)
					select {
					case <-ctx.Done():
						return
					case <-time.After(min(j.Every, pollEvery)):
					}
				}
			})
		}
	}
	start(accessrules.PlatformID, s.d.PlatformJobs)
	for _, p := range s.d.Plugins {
		start(p.Descriptor.ID, p.Jobs)
	}
	wg.Wait()
}

func (s *Service) runIfDue(ctx context.Context, pluginID string, j plugin.Job) {
	warn := func(msg string, err error) {
		if ctx.Err() == nil {
			s.d.Logger.WarnContext(ctx, msg, "plugin", pluginID, "job", j.Name, "error", err)
		}
	}
	due, err := s.claim(ctx, pluginID, j)
	if err != nil {
		warn("认领定时工作失败", err)
		return
	}
	if !due {
		return
	}
	// 期限比周期短，这样 Run 理会 ctx 时，这一次在下一次能被认领之前就结束，同一个定时工作不会在两个副本上同时跑。
	runCtx, cancel := context.WithTimeout(ctx, j.Every/2)
	defer cancel()
	// 定时工作的 panic 不能让整个 serve 退出，所以只算这一次失败。
	defer func() {
		if v := recover(); v != nil {
			s.d.Logger.ErrorContext(ctx, "定时工作 panic", "plugin", pluginID, "job", j.Name, "error", fmt.Sprintf("panic：%v", v), "stack", string(debug.Stack()))
		}
	}()
	if err := j.Run(runCtx); err != nil {
		warn("定时工作失败", err)
	}
}

func (s *Service) claim(ctx context.Context, pluginID string, j plugin.Job) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, claimTimeout)
	defer cancel()
	if pluginID != accessrules.PlatformID {
		disabled, err := s.d.Disabled.DisabledPlugins(ctx)
		if err != nil || disabled[pluginID] {
			return false, err
		}
	}
	return s.d.Claims.ClaimJob(ctx, pluginID, j.Name, j.Every)
}
