package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type ConversationPages struct {
	q *query.Queries
}

func NewConversationPages(pool *pgxpool.Pool) *ConversationPages {
	return &ConversationPages{q: query.New(pool)}
}

func (p *ConversationPages) ConversationPage(ctx context.Context, workspace plugin.Workspace, before int64, turns int) (port.ConversationPage, error) {
	kind, id := string(workspace.Kind), workspace.ID
	rows, err := p.q.ConversationPageEntries(ctx, query.ConversationPageEntriesParams{WorkspaceKind: kind, WorkspaceID: id, Before: before, NewerTurns: int32(turns - 1)})
	if err != nil {
		return port.ConversationPage{}, fmt.Errorf("读取会话的一页：%w", err)
	}
	if len(rows) == 0 {
		return port.ConversationPage{}, nil
	}
	page := port.ConversationPage{Entries: make([]agent.Entry, len(rows))}
	for i, r := range rows {
		if page.Entries[i], err = entryOf(query.SegmentEntriesRow(r)); err != nil {
			return port.ConversationPage{}, err
		}
	}
	page.More, err = p.q.HasEntriesBefore(ctx, query.HasEntriesBeforeParams{WorkspaceKind: kind, WorkspaceID: id, Seq: rows[0].Seq})
	if err != nil {
		return port.ConversationPage{}, fmt.Errorf("读取会话的一页：%w", err)
	}
	return page, nil
}
