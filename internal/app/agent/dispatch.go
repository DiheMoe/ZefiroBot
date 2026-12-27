package agent

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const sweepEvery = 10 * time.Second

// Deps.Stopping 关闭以后，正在回答的一轮照常答到 ctx 结束，但不再开始新的一轮，排着的输入留给别的实例。
// 新的一轮多半答不完就被取消，白调一次模型，还要多等别的实例接手。
func (s *Service) Run(ctx context.Context) {
	var running sync.WaitGroup
	defer running.Wait()
	idle := map[plugin.Workspace]idleConversation{}
	sweep := time.NewTicker(sweepEvery)
	defer sweep.Stop()
	s.sweep(ctx, &running)
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.d.Stopping:
			return
		case workspace := <-s.wake:
			s.startDrain(ctx, &running, workspace)
		case c := <-s.idle:
			idle[c.workspace] = c
		case <-sweep.C:
			s.sweep(ctx, &running)
			for workspace, c := range idle {
				if time.Now().After(c.expires) {
					delete(idle, workspace)
					running.Go(func() {
						defer s.recoverRun(ctx, workspace)
						s.compactIdle(ctx, c)
					})
				}
			}
		}
	}
}

func (s *Service) stopping() bool {
	select {
	case <-s.d.Stopping:
		return true
	default:
		return false
	}
}

func (s *Service) wakeUp(ctx context.Context, workspace plugin.Workspace) {
	select {
	case s.wake <- workspace:
	default:
		s.d.Logger.WarnContext(ctx, "Agent 的待处理通知已满，这条输入要等下一次扫描才会处理",
			"workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID)
	}
}

func (s *Service) sweep(ctx context.Context, running *sync.WaitGroup) {
	workspaces, err := s.WaitingWorkspaces(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.d.Logger.WarnContext(ctx, "列出要接手的工作区失败", "error", err)
		}
		return
	}
	for _, workspace := range workspaces {
		s.startDrain(ctx, running, workspace)
	}
}

func (s *Service) startDrain(ctx context.Context, running *sync.WaitGroup, workspace plugin.Workspace) {
	running.Go(func() {
		defer s.recoverRun(ctx, workspace)
		s.Drain(ctx, workspace)
	})
}

// Drain 和闲置压缩都在自己起的 goroutine 里运行，这里不恢复的话，它们的 panic 会让整个进程退出。
func (s *Service) recoverRun(ctx context.Context, workspace plugin.Workspace) {
	if r := recover(); r != nil {
		s.d.Logger.ErrorContext(ctx, "Agent 运行时发生 panic",
			"workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID, "error", fmt.Sprint(r), "stack", string(debug.Stack()))
	}
}
