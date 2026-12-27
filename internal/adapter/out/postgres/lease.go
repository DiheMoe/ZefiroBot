package postgres

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func (c *Conversation) Acquire(ctx context.Context, workspace plugin.Workspace, ttl time.Duration) (string, bool, error) {
	token := rand.Text()
	n, err := c.q.AcquireRun(ctx, query.AcquireRunParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: token, Ttl: interval(ttl)})
	if err != nil {
		return "", false, fmt.Errorf("获取租约：%w", err)
	}
	return token, n == 1, nil
}

func (c *Conversation) Renew(ctx context.Context, workspace plugin.Workspace, token string, ttl time.Duration) (bool, error) {
	n, err := c.q.RenewRun(ctx, query.RenewRunParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: token, Ttl: interval(ttl)})
	if err != nil {
		return false, fmt.Errorf("续期租约：%w", err)
	}
	return n == 1, nil
}

func (c *Conversation) Release(ctx context.Context, workspace plugin.Workspace, token string) error {
	if err := c.q.ReleaseRun(ctx, query.ReleaseRunParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: token}); err != nil {
		return fmt.Errorf("释放租约：%w", err)
	}
	return nil
}

func (c *Conversation) StartAnswering(ctx context.Context, workspace plugin.Workspace, t port.RunningTurn) (bool, error) {
	n, err := c.q.StartAnswering(ctx, query.StartAnsweringParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: t.Token, Seq: t.Seq, Openids: t.Speakers})
	if err != nil {
		return false, fmt.Errorf("记下进行中的一轮：%w", err)
	}
	return n == 1, nil
}

func (c *Conversation) StopAnswering(ctx context.Context, workspace plugin.Workspace, t port.RunningTurn) (agent.StopKind, error) {
	stop, err := c.q.StopAnswering(ctx, query.StopAnsweringParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: t.Token, Seq: t.Seq})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return agent.NotStopped, port.ErrConflict
	case err != nil:
		return agent.NotStopped, fmt.Errorf("结束进行中的一轮：%w", err)
	}
	return agent.StopKind(deref(stop)), nil
}

func (c *Conversation) RunningTurn(ctx context.Context, workspace plugin.Workspace) (port.RunningTurn, bool, error) {
	row, err := c.q.RunningTurn(ctx, query.RunningTurnParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return port.RunningTurn{}, false, nil
	case err != nil:
		return port.RunningTurn{}, false, fmt.Errorf("读取进行中的一轮：%w", err)
	}
	return port.RunningTurn{Token: row.Owner, Seq: row.Seq, Speakers: row.Openids}, true, nil
}

func (c *Conversation) RequestStop(ctx context.Context, workspace plugin.Workspace, t port.RunningTurn, stop agent.StopKind) (bool, error) {
	n, err := c.q.RequestStop(ctx, query.RequestStopParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: t.Token, Seq: t.Seq, Stop: string(stop)})
	if err != nil {
		return false, fmt.Errorf("请求停止进行中的一轮：%w", err)
	}
	return n == 1, nil
}

func (c *Conversation) StopRequested(ctx context.Context, workspace plugin.Workspace, t port.RunningTurn) (bool, error) {
	stop, err := c.q.StopRequested(ctx, query.StopRequestedParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: t.Token, Seq: t.Seq})
	if err != nil {
		return false, fmt.Errorf("读取停止请求：%w", err)
	}
	return stop, nil
}

func lockRun(ctx context.Context, q *query.Queries, workspace plugin.Workspace, token string) error {
	_, err := q.LockRun(ctx, query.LockRunParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: token})
	if errors.Is(err, pgx.ErrNoRows) {
		return port.ErrConflict
	}
	return err
}

var _ port.Leases = (*Conversation)(nil)
