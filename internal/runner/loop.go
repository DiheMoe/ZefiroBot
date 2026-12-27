package runner

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/rmtree"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const pollEvery = 10 * time.Second

func (r *Runner) Run(ctx context.Context) error {
	if err := r.sandboxes.Check(ctx); err != nil {
		return err
	}
	if err := r.cleanup(ctx); err != nil {
		return err
	}
	r.log.InfoContext(ctx, "Runner 已启动", "runner", r.cfg.ID, "repos", r.repoNames(), "concurrency", r.cfg.Concurrency)

	slots := make(chan struct{}, r.cfg.Concurrency)
	var tasks sync.WaitGroup
	defer tasks.Wait()
	tasks.Go(func() { r.keepSweeping(ctx) })
	leaseID := ""
	next := time.NewTimer(0)
	defer next.Stop()
	for {
		// 领任务的请求比 pollEvery 慢时，它返回的那一刻 next.C 和 ctx.Done() 可能同时就绪，select 随机选一个，所以选完以后再看一次 ctx。
		select {
		case <-ctx.Done():
		case <-next.C:
		}
		if ctx.Err() != nil {
			r.log.InfoContext(ctx, "Runner 开始退出，叫停正在跑的任务")
			return nil
		}
		next.Reset(pollEvery)
		leaseID = r.poll(ctx, leaseID, slots, &tasks)
	}
}

// 上一次运行留下的沙箱里可能还有编码代理的凭证，只有这里会删掉它们，所以列不出来时返回错误，让进程退出重启，不接着领任务。
func (r *Runner) cleanup(ctx context.Context) error {
	taskIDs, err := r.sandboxes.RemoveLeftovers()
	if err != nil {
		return err
	}
	for _, taskID := range taskIDs {
		if err := rmtree.Remove(r.outDir(taskID)); err != nil {
			r.log.WarnContext(ctx, "清理上一次运行留下的输出目录失败", "task", taskID, "error", err)
		}
		err := r.mainProgram.Finish(ctx, taskID, failedWith(api.FailureRunnerRestarted))
		switch {
		case err == nil:
			r.log.WarnContext(ctx, "上一次运行留下的任务已经上报为失败", "task", taskID)
		case errors.Is(err, ErrConflict):
			r.log.InfoContext(ctx, "上一次运行留下的任务，主程序已经给了它结局", "task", taskID)
		default:
			r.log.WarnContext(ctx, "上一次运行留下的任务没能上报，租约过期以后主程序会把它记为失败", "task", taskID, "error", err)
		}
	}
	return nil
}

func (r *Runner) repoNames() []string {
	return slices.Sorted(maps.Keys(r.cfg.Repos))
}

// 没有空闲的名额或者正在暂停时只向主程序报到，这样 Runner 仍然算在线。
// 返回值是下一次要用的租约编号。
// 这次没有处理成时原样返回，下一次用同一个编号再领，主程序已经分给它的任务才不会没人跑。
// 有编号等着重发时，暂停和名额都不拦它，因为那个任务在主程序那边可能已经是运行中。
func (r *Runner) poll(ctx context.Context, leaseID string, slots chan struct{}, tasks *sync.WaitGroup) string {
	version, repos := r.cfg.Version, r.repoNames()
	if leaseID == "" && (len(slots) == cap(slots) || r.paused()) {
		if err := r.mainProgram.Register(ctx, r.cfg.ID, api.RegisterRequest{Version: version, Repos: repos}); err != nil && ctx.Err() == nil {
			r.log.WarnContext(ctx, "向主程序报到失败", "error", err)
		}
		return leaseID
	}
	if leaseID == "" {
		leaseID = rand.Text()
	}
	// 停止信号不取消领任务的请求，因为请求到了主程序的话，任务可能已经分给了这个 Runner，取消了就没人跑它，要等租约过期才记为失联。
	task, err := r.mainProgram.Claim(context.WithoutCancel(ctx), api.LeaseRequest{ID: leaseID, Runner: r.cfg.ID, Version: version, Repos: repos})
	switch {
	case err == nil && task == nil:
		return ""
	case err == nil:
		slots <- struct{}{}
		tasks.Go(func() {
			defer func() { <-slots }()
			r.run(ctx, leaseID, *task)
		})
		return ""
	case errors.Is(err, ErrUnsupported):
		// 任务已经分给了这个 Runner，不交结果的话，发起它的人要等租约过期才知道没有人做。
		log := r.log.With("task", task.ID)
		log.ErrorContext(ctx, "领到的任务种类不认识，要更新 Runner", "error", err)
		tasks.Go(func() {
			r.deliver(ctx, task.ID, nil, failedWith(api.FailureUnknownKind), log)
		})
		return ""
	case refused(err):
		r.log.WarnContext(ctx, "主程序拒绝了领任务的请求", "error", err)
		return ""
	case ctx.Err() != nil:
		r.log.WarnContext(ctx, "停止时领任务失败，主程序可能已经把任务分给了这个 Runner，要等租约过期才记为失联", "error", err)
	default:
		r.log.WarnContext(ctx, "领任务失败，下一次用同一个租约编号再领", "error", err)
	}
	return leaseID
}
