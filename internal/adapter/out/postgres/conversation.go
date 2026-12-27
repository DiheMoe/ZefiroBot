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

type Conversation struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func NewConversation(pool *pgxpool.Pool) *Conversation {
	return &Conversation{pool: pool, q: query.New(pool)}
}

func (c *Conversation) Segment(ctx context.Context, workspace plugin.Workspace) ([]agent.Entry, error) {
	rows, err := c.q.SegmentEntries(ctx, query.SegmentEntriesParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	if err != nil {
		return nil, fmt.Errorf("读取会话：%w", err)
	}
	entries := make([]agent.Entry, len(rows))
	for i, r := range rows {
		if entries[i], err = entryOf(r); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func entryOf(r query.SegmentEntriesRow) (agent.Entry, error) {
	e := agent.Entry{Seq: r.Seq, At: r.CreatedAt}
	var err error
	switch r.Kind {
	case "start":
		e.Start = &agent.Start{PersonaID: deref(r.PersonaID), Summary: deref(r.Summary), FirstKept: deref(r.FirstKeptSeq), PrunedBefore: deref(r.PrunedBeforeSeq)}
		if e.Start.Recalls, err = decodeRecalls(r.Recalls); err == nil {
			e.Start.Skills, err = decodeSkillCatalog(r.Skills)
		}
	case "user":
		if e.User, err = decodeMessages(r.Messages); err == nil {
			e.Recalls, err = decodeRecalls(r.Recalls)
		}
		e.Forgotten, e.TaskUpdates = r.Forgotten, r.TaskUpdates
	case "assistant":
		e.Reply = &agent.Reply{
			Protocol:    agent.Protocol(deref(r.Protocol)),
			ProviderID:  deref(r.ProviderID),
			Model:       deref(r.Model),
			Effort:      agent.Effort(deref(r.Effort)),
			Raw:         r.Raw,
			Text:        deref(r.Text),
			StopReason:  agent.StopReason(deref(r.StopReason)),
			Fingerprint: deref(r.Fingerprint),
		}
		e.Reply.Uses, err = decodeUses(r.Uses)
	case "tool":
		e.Results, err = decodeResults(r.Results)
	}
	if err != nil {
		return agent.Entry{}, fmt.Errorf("读取第 %d 条条目：%w", r.Seq, err)
	}
	return e, nil
}

func (c *Conversation) Append(ctx context.Context, workspace plugin.Workspace, token string, e agent.Entry, index []agent.SearchableText) error {
	params, err := entryParams(workspace, e)
	if err != nil {
		return err
	}
	err = inTx(ctx, c.pool, func(q *query.Queries) error {
		if err := lockRun(ctx, q, workspace, token); err != nil {
			return err
		}
		if err := q.InsertEntry(ctx, params); err != nil {
			return err
		}
		return indexTexts(ctx, q, workspace, index)
	})
	return mapConflict(err, "追加会话条目")
}

func (c *Conversation) AppendStart(ctx context.Context, workspace plugin.Workspace, token string, e agent.Entry, digest *port.Digest) error {
	params, err := entryParams(workspace, e)
	if err != nil {
		return err
	}
	err = inTx(ctx, c.pool, func(q *query.Queries) error {
		if err := lockRun(ctx, q, workspace, token); err != nil {
			return err
		}
		if err := q.InsertEntry(ctx, params); err != nil || digest == nil {
			return err
		}
		return q.InsertDigest(ctx, query.InsertDigestParams{
			WorkspaceKind: string(workspace.Kind),
			WorkspaceID:   workspace.ID,
			FromSeq:       digest.From,
			ToSeq:         digest.To,
			OpenID:        digest.RequesterID,
			CreatedAt:     e.At,
		})
	})
	return mapConflict(err, "追加开始条目")
}

func (c *Conversation) EntriesBetween(ctx context.Context, workspace plugin.Workspace, from, to int64) ([]agent.Entry, error) {
	rows, err := c.q.EntriesBetween(ctx, query.EntriesBetweenParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, FromSeq: from, ToSeq: to})
	if err != nil {
		return nil, fmt.Errorf("读取要整理记忆的条目：%w", err)
	}
	entries := make([]agent.Entry, len(rows))
	for i, r := range rows {
		if entries[i], err = entryOf(query.SegmentEntriesRow(r)); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func (c *Conversation) QueueLen(ctx context.Context, workspace plugin.Workspace) (int, error) {
	n, err := c.q.QueueLen(ctx, query.QueueLenParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	if err != nil {
		return 0, fmt.Errorf("读取队列长度：%w", err)
	}
	return int(n), nil
}

func (c *Conversation) Enqueue(ctx context.Context, workspace plugin.Workspace, m agent.Message) error {
	params, err := enqueueParams(workspace, m)
	if err != nil {
		return err
	}
	if err := c.q.Enqueue(ctx, params); err != nil {
		return fmt.Errorf("写入队列：%w", err)
	}
	return nil
}

func enqueueParams(workspace plugin.Workspace, m agent.Message) (query.EnqueueParams, error) {
	quote, err := encodeQuote(m.Quote)
	if err != nil {
		return query.EnqueueParams{}, err
	}
	images, err := encodeImages(m.Images)
	if err != nil {
		return query.EnqueueParams{}, err
	}
	return query.EnqueueParams{
		WorkspaceKind: string(workspace.Kind),
		WorkspaceID:   workspace.ID,
		OpenID:        m.SpeakerID,
		Nickname:      m.Nickname,
		Text:          m.Text,
		Voices:        m.Voices,
		Images:        images,
		Quote:         quote,
		ReplyTo:       nonZero(m.ReplyTo),
		ReceivedAt:    m.At,
		SuperUser:     m.SuperUser,
		Role:          string(m.Role),
	}, nil
}

func (c *Conversation) Queue(ctx context.Context, workspace plugin.Workspace) ([]port.Queued, error) {
	rows, err := c.q.Queue(ctx, query.QueueParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	if err != nil {
		return nil, fmt.Errorf("读取队列：%w", err)
	}
	out := make([]port.Queued, len(rows))
	for i, r := range rows {
		quote, err := decodeQuote(r.Quote)
		if err != nil {
			return nil, fmt.Errorf("读取队列里的第 %d 条输入：%w", r.ID, err)
		}
		images, err := decodeImages(r.Images)
		if err != nil {
			return nil, fmt.Errorf("读取队列里的第 %d 条输入：%w", r.ID, err)
		}
		m := agent.Message{
			SpeakerID: r.OpenID,
			Nickname:  r.Nickname,
			Text:      r.Text,
			Voices:    r.Voices,
			Images:    images,
			Quote:     quote,
			At:        r.ReceivedAt,
			Addressed: true,
			ReplyTo:   deref(r.ReplyTo),
			SuperUser: r.SuperUser,
			Role:      plugin.Role(r.Role),
		}
		out[i] = port.Queued{ID: r.ID, Message: m}
	}
	return out, nil
}

func (c *Conversation) DropQueued(ctx context.Context, workspace plugin.Workspace, token string, ids []int64) error {
	err := inTx(ctx, c.pool, func(q *query.Queries) error {
		if err := lockRun(ctx, q, workspace, token); err != nil {
			return err
		}
		_, err := q.DeleteQueued(ctx, query.DeleteQueuedParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Ids: ids})
		return err
	})
	return mapConflict(err, "丢掉队列里的输入")
}

func (c *Conversation) AppendChat(ctx context.Context, workspace plugin.Workspace, m agent.Message) error {
	quote, err := encodeQuote(m.Quote)
	if err != nil {
		return err
	}
	images, err := encodeImages(m.Images)
	if err != nil {
		return err
	}
	err = inTx(ctx, c.pool, func(q *query.Queries) error {
		err := q.InsertChat(ctx, query.InsertChatParams{
			WorkspaceKind: string(workspace.Kind),
			WorkspaceID:   workspace.ID,
			OpenID:        m.SpeakerID,
			Nickname:      m.Nickname,
			Text:          m.Text,
			Voices:        m.Voices,
			Images:        images,
			Quote:         quote,
			ReceivedAt:    m.At,
			SuperUser:     m.SuperUser,
		})
		if err != nil {
			return err
		}
		return q.TrimChat(ctx, query.TrimChatParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Keep: agent.ChatKept})
	})
	if err != nil {
		return fmt.Errorf("保存群聊记录：%w", err)
	}
	return nil
}

func (c *Conversation) Chat(ctx context.Context, workspace plugin.Workspace) ([]port.ChatRecord, error) {
	rows, err := c.q.Chat(ctx, query.ChatParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Keep: agent.ChatKept})
	if err != nil {
		return nil, fmt.Errorf("读取群聊记录：%w", err)
	}
	records := make([]port.ChatRecord, len(rows))
	for i, r := range rows {
		quote, err := decodeQuote(r.Quote)
		if err != nil {
			return nil, fmt.Errorf("读取第 %d 条群聊记录：%w", r.ID, err)
		}
		images, err := decodeImages(r.Images)
		if err != nil {
			return nil, fmt.Errorf("读取第 %d 条群聊记录：%w", r.ID, err)
		}
		m := agent.Message{
			SpeakerID: r.OpenID,
			Nickname:  r.Nickname,
			Text:      r.Text,
			Voices:    r.Voices,
			Images:    images,
			Quote:     quote,
			At:        r.ReceivedAt,
			SuperUser: r.SuperUser,
		}
		records[i] = port.ChatRecord{ID: r.ID, Message: m}
	}
	return records, nil
}

// chat 里的记录在读出以后可能已经被 AppendChat 裁掉，所以不核对删掉的行数。
func (c *Conversation) CommitTurn(ctx context.Context, workspace plugin.Workspace, token string, e agent.Entry, taken, chat []int64) error {
	params, err := entryParams(workspace, e)
	if err != nil {
		return err
	}
	err = inTx(ctx, c.pool, func(q *query.Queries) error {
		if err := lockRun(ctx, q, workspace, token); err != nil {
			return err
		}
		n, err := q.DeleteQueued(ctx, query.DeleteQueuedParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Ids: taken})
		if err != nil {
			return err
		}
		if n != int64(len(taken)) {
			return port.ErrConflict
		}
		if err := q.DeleteChat(ctx, query.DeleteChatParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Ids: chat}); err != nil {
			return err
		}
		if err := q.InsertEntry(ctx, params); err != nil {
			return err
		}
		return q.RecordUnfinishedTurn(ctx, query.RecordUnfinishedTurnParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: token, Seq: e.Seq})
	})
	return mapConflict(err, "提交一轮输入")
}

func (c *Conversation) UnfinishedTurn(ctx context.Context, workspace plugin.Workspace) (port.UnfinishedTurn, error) {
	row, err := c.q.UnfinishedTurn(ctx, query.UnfinishedTurnParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	if err != nil {
		return port.UnfinishedTurn{}, mapNotFound(err, "读取还没收尾的一轮")
	}
	return port.UnfinishedTurn{Seq: row.Seq, Resumes: int(row.Resumes), Stop: agent.StopKind(deref(row.Stop)), TaskID: deref(row.TaskID)}, nil
}

func (c *Conversation) SetTurnTask(ctx context.Context, workspace plugin.Workspace, token string, seq, taskID int64) error {
	n, err := c.q.SetTurnTask(ctx, query.SetTurnTaskParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: token, Seq: seq, TaskID: &taskID})
	return changedOrConflict(n, err, "记下这一轮发起的任务")
}

func (c *Conversation) ResumeTurn(ctx context.Context, workspace plugin.Workspace, token string, seq int64) error {
	n, err := c.q.ResumeTurn(ctx, query.ResumeTurnParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: token, Seq: seq})
	return changedOrConflict(n, err, "记下续做一轮")
}

func (c *Conversation) FinishTurn(ctx context.Context, workspace plugin.Workspace, token string, seq int64) error {
	n, err := c.q.FinishTurn(ctx, query.FinishTurnParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Owner: token, Seq: seq})
	return changedOrConflict(n, err, "给一轮收尾")
}

func (c *Conversation) WaitingWorkspaces(ctx context.Context) ([]plugin.Workspace, error) {
	rows, err := c.q.WaitingWorkspaces(ctx)
	if err != nil {
		return nil, fmt.Errorf("列出要接手的工作区：%w", err)
	}
	workspaces := make([]plugin.Workspace, len(rows))
	for i, r := range rows {
		workspaces[i] = plugin.Workspace{Kind: plugin.WorkspaceKind(r.WorkspaceKind), ID: r.WorkspaceID}
	}
	return workspaces, nil
}

func entryParams(workspace plugin.Workspace, e agent.Entry) (query.InsertEntryParams, error) {
	p := query.InsertEntryParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Seq: e.Seq, CreatedAt: e.At}
	switch {
	case e.Start != nil:
		p.Kind = "start"
		p.PersonaID = nonZero(e.Start.PersonaID)
		p.Summary = nonZero(e.Start.Summary)
		p.FirstKeptSeq = nonZero(e.Start.FirstKept)
		p.PrunedBeforeSeq = nonZero(e.Start.PrunedBefore)
		data, err := encodeRecalls(e.Start.Recalls)
		if err != nil {
			return query.InsertEntryParams{}, err
		}
		p.Recalls = data
		if p.Skills, err = encodeSkillCatalog(e.Start.Skills); err != nil {
			return query.InsertEntryParams{}, err
		}
	case e.Reply != nil:
		p.Kind = "assistant"
		p.Protocol = nonZero(string(e.Reply.Protocol))
		p.ProviderID = nonZero(e.Reply.ProviderID)
		p.Model = nonZero(e.Reply.Model)
		p.Effort = nonZero(string(e.Reply.Effort))
		p.Raw = e.Reply.Raw
		p.Text = nonZero(e.Reply.Text)
		p.StopReason = nonZero(string(e.Reply.StopReason))
		p.Fingerprint = nonZero(e.Reply.Fingerprint)
		uses, err := encodeUses(e.Reply.Uses)
		if err != nil {
			return query.InsertEntryParams{}, err
		}
		p.Uses = uses
	case e.Results != nil:
		p.Kind = "tool"
		data, err := encodeResults(e.Results)
		if err != nil {
			return query.InsertEntryParams{}, err
		}
		p.Results = data
	default:
		p.Kind = "user"
		data, err := encodeMessages(e.User)
		if err != nil {
			return query.InsertEntryParams{}, err
		}
		p.Messages = data
		if p.Recalls, err = encodeRecalls(e.Recalls); err != nil {
			return query.InsertEntryParams{}, err
		}
		p.Forgotten, p.TaskUpdates = e.Forgotten, e.TaskUpdates
	}
	return p, nil
}
