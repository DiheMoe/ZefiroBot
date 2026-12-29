package task

import (
	"context"

	rules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func (su *SuperUser) CommitAuthor(ctx context.Context) (rules.CommitAuthor, error) {
	return su.s.d.Tasks.CommitAuthor(ctx)
}

func (su *SuperUser) SetCommitAuthor(ctx context.Context, a rules.CommitAuthor) error {
	if err := a.Check(); err != nil {
		return err
	}
	if err := su.s.d.Tasks.SetCommitAuthor(ctx, a); err != nil {
		return err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户设置了沙箱提交署名", "actor_openid", plugin.ShortID(su.actor.ID))
	return nil
}
