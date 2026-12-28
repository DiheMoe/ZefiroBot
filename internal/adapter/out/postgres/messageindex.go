package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func (c *Conversation) SearchChat(ctx context.Context, workspace plugin.Workspace, q port.ChatQuery, now time.Time, limit int) ([]agent.SearchableText, []string, error) {
	var terms []string
	if q.Text != "" {
		var err error
		if terms, err = searchTerms(q.Text); err != nil {
			return nil, nil, err
		}
		if onlyLone(terms) {
			return nil, nil, port.ErrChatQueryTooShort
		}
	}
	for _, tsquery := range tsqueries(terms) {
		rows, err := c.q.SearchChat(ctx, query.SearchChatParams{
			WorkspaceKind: string(workspace.Kind),
			WorkspaceID:   workspace.ID,
			Query:         tsquery,
			OpenID:        q.SpeakerID,
			Since:         q.Since,
			Until:         q.Until,
			Now:           now,
			HalfLife:      agent.SearchHalfLife.Seconds(),
			Hits:          int32(limit),
		})
		if err != nil {
			return nil, nil, fmt.Errorf("搜索会话日志：%w", err)
		}
		if len(rows) == 0 {
			continue
		}
		texts := make([]agent.SearchableText, len(rows))
		for i, r := range rows {
			texts[i] = agent.SearchableText{Seq: r.Seq, Part: int(r.Part), Kind: agent.SearchableKind(r.Kind), SpeakerID: r.OpenID, Nickname: r.Nickname, At: r.SentAt, Text: r.Text}
		}
		return texts, terms, nil
	}
	return nil, nil, nil
}

func indexTexts(ctx context.Context, q *query.Queries, workspace plugin.Workspace, texts []agent.SearchableText) error {
	var params []query.IndexMessageParams
	for _, t := range texts {
		tokens := indexTokens(t.Text)
		if tokens == "" {
			continue
		}
		params = append(params, query.IndexMessageParams{
			WorkspaceKind: string(workspace.Kind),
			WorkspaceID:   workspace.ID,
			Seq:           t.Seq,
			Part:          int32(t.Part),
			Kind:          string(t.Kind),
			OpenID:        t.SpeakerID,
			Nickname:      t.Nickname,
			SentAt:        t.At,
			Text:          t.Text,
			Tokens:        tokens,
		})
	}
	if len(params) == 0 {
		return nil
	}
	var locks []string
	for _, p := range params {
		if p.OpenID != "" {
			locks = append(locks, personLock(p.OpenID))
		}
	}
	// 要按同样的顺序拿锁，两个事务才不会各拿一把再互相等。
	slices.Sort(locks)
	locks = slices.Compact(locks)
	var errs []error
	collect := func(_ int, err error) { errs = append(errs, err) }
	if len(locks) > 0 {
		q.ShareMemoryLock(ctx, locks).Exec(collect)
	}
	q.IndexMessage(ctx, params).Exec(collect)
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("写入搜索索引：%w", err)
	}
	return nil
}
