package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

type ExpiredRows struct {
	q *query.Queries
}

func NewExpiredRows(pool *pgxpool.Pool) *ExpiredRows {
	return &ExpiredRows{q: query.New(pool)}
}

// 读这些表的代码要自己挑掉过期的行，不能靠这里的清理，因为清理可能晚跑或者没跑成。
// 群聊记录是例外，交给模型时从这次要回答的消息往前算 agent.ChatWindow，不看现在的时间，所以过期的记录有没有清掉会影响背景。
func (e *ExpiredRows) Delete(ctx context.Context) error {
	for _, del := range []func(context.Context) error{
		e.q.DeleteExpiredBotStore,
		e.q.DeleteExpiredOnceClaims,
		e.q.DeleteOldHourlyAsks,
		e.q.DeleteExpiredWebAttempts,
		e.q.DeleteExpiredPasswordResets,
		e.q.DeleteExpiredSharedDocuments,
		e.q.DeleteExpiredWebsites,
		func(ctx context.Context) error { return e.q.DeleteOldChat(ctx, interval(agent.ChatWindow)) },
	} {
		if err := del(ctx); err != nil {
			return fmt.Errorf("删除过期的行：%w", err)
		}
	}
	return nil
}
