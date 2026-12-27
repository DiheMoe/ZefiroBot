package displayname

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	runes            = 64
	workspaceNameTTL = 24 * time.Hour
	// 查不到的名字一小时内不再查，否则机器人退出了的群，每刷新一次网页都要向平台查一次，还要等到超时。
	failureTTL = time.Hour
)

func Clean(name string) string {
	return truncate.RunesEllipsis(strings.Join(strings.Fields(name), " "), runes)
}

// Resolver 记着最近查不到的名字，所以整个进程只建一个，由组装根交给各个用例。
type Resolver struct {
	store     port.Names
	directory port.WorkspaceDirectory
	logger    *slog.Logger
	mu        sync.Mutex
	failed    map[plugin.Workspace]time.Time
}

func NewResolver(store port.Names, directory port.WorkspaceDirectory, logger *slog.Logger) *Resolver {
	return &Resolver{store: store, directory: directory, logger: logger, failed: map[plugin.Workspace]time.Time{}}
}

// 查不到时仍然用存着的旧名字，连旧名字都没有的不在结果里。
// budget 是这一次最多花多久向平台查名字，到时间还没查的就不查了。
func (r *Resolver) WorkspaceNames(ctx context.Context, kind plugin.WorkspaceKind, ids []string, now time.Time, budget time.Duration) (map[string]string, error) {
	ids = unique(ids)
	stored, err := r.store.WorkspaceNames(ctx, kind, ids)
	if err != nil {
		return nil, err
	}
	lookups, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	names := make(map[string]string, len(ids))
	failed := 0
	var failure error
	for _, id := range ids {
		old, ok := stored[id]
		if ok {
			names[id] = old.Name
		}
		workspace := plugin.Workspace{Kind: kind, ID: id}
		if ok && now.Sub(old.At) < workspaceNameTTL || lookups.Err() != nil || r.failedRecently(workspace, now) {
			continue
		}
		name, err := r.directory.WorkspaceName(lookups, workspace)
		if err != nil {
			// 是这次请求自己的期限到了或者被取消了，平台不一定查不到，下次还要查。
			if lookups.Err() == nil {
				r.fail(workspace, now)
			}
			failed++
			failure = err
			continue
		}
		name = Clean(name)
		names[id] = name
		if err := r.store.SaveWorkspaceName(ctx, workspace, name, now); err != nil {
			r.logger.WarnContext(ctx, "存下查到的名字失败", "workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID, "error", err)
		}
	}
	if failed > 0 {
		r.logger.WarnContext(ctx, "有的名字向平台查不到，显示的是编号", "workspace_kind", string(kind), "failed", failed, "error", failure)
	}
	return names, nil
}

func unique(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (r *Resolver) failedRecently(workspace plugin.Workspace, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	at, ok := r.failed[workspace]
	if ok && now.Sub(at) >= failureTTL {
		delete(r.failed, workspace)
		return false
	}
	return ok
}

func (r *Resolver) fail(workspace plugin.Workspace, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failed[workspace] = now
}
