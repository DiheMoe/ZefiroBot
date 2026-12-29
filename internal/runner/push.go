package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const pushTimeout = 2 * time.Minute

// 一个一个地推送，所以主程序收到结果以前，同一个分支不会推送两次。
func (r *Runner) keepPushing(ctx context.Context) {
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.pushRequested(ctx)
		}
	}
}

func (r *Runner) pushRequested(ctx context.Context) {
	pushes, err := r.mainProgram.Pushes(ctx, r.cfg.ID)
	if err != nil {
		if ctx.Err() == nil {
			r.log.WarnContext(ctx, "取要推送的分支失败", "error", err)
		}
		return
	}
	for _, p := range pushes {
		result, err := r.push(ctx, p)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			r.log.WarnContext(ctx, "推送分支失败", "task", p.TaskID, "error", err)
			result.Failure = err.Error()
		}
		if err := r.mainProgram.Pushed(ctx, p.ID, result); err != nil {
			r.log.WarnContext(ctx, "交推送的结果失败", "task", p.TaskID, "error", err)
		}
	}
}

func (r *Runner) push(ctx context.Context, p api.Push) (result api.PushResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	gitDir, registered := r.cfg.Repos[p.Target]
	if !registered && (!strings.HasPrefix(p.Target, "https://") || hasDotSegment(p.Target)) {
		return result, errors.New("仓库没有登记")
	}
	to := cmp.Or(p.Repo, p.Target)
	if p.Repo == "" && registered {
		if to, err = r.sandboxes.Origin(ctx, gitDir); err != nil {
			return result, err
		}
	}
	repo, host := httpsAddress(to)
	if host != p.Host {
		return result, fmt.Errorf("仓库的地址不在 %s 上", p.Host)
	}
	result.Repo = repo
	result.DefaultBranch, err = r.sandboxes.Push(ctx, PushSpec{
		Repo:         r.bareRepo(p.Target),
		Branch:       "task/" + taskName(p.TaskID),
		Address:      repo,
		RemoteBranch: p.Branch,
		Username:     p.Username,
		Password:     p.Password,
	})
	return result, err
}

// remote 可能是 https 地址、ssh 地址或者 git@host:path，里面可能带着用户名和密码，都去掉。
func httpsAddress(remote string) (address, host string) {
	path := ""
	if u, err := url.Parse(remote); err == nil && u.Host != "" {
		host, path = u.Hostname(), u.Path
	} else {
		_, scp, _ := strings.Cut(remote, "@")
		host, path, _ = strings.Cut(scp, ":")
	}
	return "https://" + host + "/" + strings.TrimSuffix(strings.Trim(path, "/"), ".git"), host
}
