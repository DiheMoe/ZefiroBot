package task

import (
	"context"
	"slices"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// Runner 每 10 秒来取一次，推送一般只要几秒。
	pushPatience = time.Minute
	pushCheck    = time.Second
)

var ErrRunnerOffline = refusal.New(refusal.Unavailable, "现在没有在线的 Runner")

// PushBranch 等到有结果才返回，等不到时返回的 FinishedAt 是零值，Runner 之后还会接着推送。
func (su *SuperUser) PushBranch(ctx context.Context, id int64, repo, branch string) (rules.Push, error) {
	now := time.Now()
	t, err := su.Task(ctx, id)
	if err != nil {
		return rules.Push{}, err
	}
	push, err := t.RequestPush(repo, branch, now)
	if err != nil {
		return rules.Push{}, err
	}
	runners, err := su.s.d.Tasks.Runners(ctx)
	switch {
	case err != nil:
		return rules.Push{}, err
	case !rules.Online(runners, now):
		return rules.Push{}, ErrRunnerOffline
	}
	if push, err = su.s.d.Tasks.AddPush(ctx, push); err != nil {
		return rules.Push{}, err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户要求推送任务的分支", "actor_openid", plugin.ShortID(su.actor.ID), "task", id, "repo", push.Repo, "branch", push.Branch)
	for time.Since(now) < pushPatience {
		select {
		case <-ctx.Done():
			return push, ctx.Err()
		case <-time.After(pushCheck):
		}
		if push, err = su.s.d.Tasks.Push(ctx, push.ID); err != nil || !push.FinishedAt.IsZero() {
			return push, err
		}
	}
	return push, nil
}

type WaitingPush struct {
	port.WaitingPush
	Login port.GitLogin
}

func (s *Service) WaitingPushes(ctx context.Context, runnerID string) ([]WaitingPush, error) {
	waiting, err := s.d.RunnerTasks.WaitingPushes(ctx, runnerID, time.Now().Add(-rules.PushWindow))
	if err != nil || len(waiting) == 0 {
		return nil, err
	}
	key, err := s.toolKey(ctx, agentrules.CodeHostWriteTool)
	host := s.d.CodeHosts[key.Service]
	if err != nil || host == nil || key.APIKey == "" {
		return nil, err
	}
	pushes := make([]WaitingPush, len(waiting))
	for i, w := range waiting {
		pushes[i] = WaitingPush{WaitingPush: w, Login: host.GitLogin(key.APIKey)}
	}
	return pushes, nil
}

func (s *Service) Pushed(ctx context.Context, id int64, repo, defaultBranch, failure string) error {
	return s.d.RunnerTasks.FinishPush(ctx, rules.Push{ID: id}.Finish(repo, defaultBranch, failure, time.Now()))
}

func (s *Service) toolKey(ctx context.Context, tool string) (port.ToolKey, error) {
	keys, err := s.d.ToolKeys.ToolKeys(ctx)
	if i := slices.IndexFunc(keys, func(k port.ToolKey) bool { return k.Tool == tool }); i >= 0 {
		return keys[i], nil
	}
	return port.ToolKey{}, err
}
