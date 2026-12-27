package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type Memories struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func NewMemories(pool *pgxpool.Pool) *Memories {
	return &Memories{pool: pool, q: query.New(pool)}
}

// 一个人的个人记忆的写入、关闭个人记忆和他的消息进索引都拿这把锁，进索引拿的是共享锁。
// 否则关闭的同时写进来的记忆或者索引里的消息，关闭以后还会留下。
func personLock(subject string) string { return "person:" + subject }

func memoryScopeLock(m agent.Memory) string {
	switch m.Scope {
	case agent.PersonMemory:
		return personLock(m.Subject)
	case agent.GroupMemory:
		return "workspace:" + string(m.Workspace.Kind) + ":" + m.Workspace.ID
	}
	return "global"
}

func (s *Memories) SaveMemory(ctx context.Context, m agent.Memory, replace int64, check func([]agent.Memory, bool) error) (int64, error) {
	kind, id := workspaceOf(m)
	var saved int64
	var refused error
	err := inTx(ctx, s.pool, func(q *query.Queries) error {
		if err := q.LockMemories(ctx, memoryScopeLock(m)); err != nil {
			return err
		}
		rows, err := q.MemoriesInScope(ctx, query.MemoriesInScopeParams{Scope: string(m.Scope), WorkspaceKind: kind, WorkspaceID: id, SubjectOpenid: nonZero(m.Subject)})
		if err != nil {
			return err
		}
		optedOut := false
		if m.Scope == agent.PersonMemory {
			if optedOut, err = q.OptedOut(ctx, m.Subject); err != nil {
				return err
			}
		}
		if refused = check(memoriesOf(rows), optedOut); refused != nil {
			return refused
		}
		if replace != 0 {
			if _, err := q.DeleteMemory(ctx, replace); err != nil {
				return err
			}
		}
		saved, err = q.InsertMemory(ctx, query.InsertMemoryParams{
			Scope:         string(m.Scope),
			WorkspaceKind: kind,
			WorkspaceID:   id,
			SubjectOpenid: nonZero(m.Subject),
			Content:       m.Content,
			AuthorOpenid:  m.AuthorID,
			AuthorName:    m.AuthorName,
			Source:        string(m.Source),
			CreatedAt:     m.CreatedAt,
		})
		return err
	})
	switch {
	case refused != nil:
		return 0, refused
	case err != nil:
		return 0, fmt.Errorf("保存记忆：%w", err)
	}
	return saved, nil
}

func (s *Memories) DeleteMemory(ctx context.Context, id int64, at time.Time) (agent.Memory, error) {
	var deleted []agent.Memory
	err := inTx(ctx, s.pool, func(q *query.Queries) error {
		rows, err := q.DeleteMemory(ctx, id)
		if err != nil {
			return err
		}
		deleted = memoriesOf(rows)
		for _, m := range deleted {
			switch m.Scope {
			case agent.PersonMemory:
				err = raiseFloor(ctx, q, m.Scope, plugin.Workspace{}, m.Subject, at)
			case agent.GroupMemory:
				err = raiseFloor(ctx, q, m.Scope, m.Workspace, "", at)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	switch {
	case err != nil:
		return agent.Memory{}, fmt.Errorf("删除记忆：%w", err)
	case len(deleted) == 0:
		return agent.Memory{}, port.ErrNotFound
	}
	return deleted[0], nil
}

// scope 是个人记忆时 workspace 要传零值，这个下限管 subject 在所有工作区的话，DigestFloors 也只读这样的行。
func raiseFloor(ctx context.Context, q *query.Queries, scope agent.MemoryScope, workspace plugin.Workspace, subject string, at time.Time) error {
	return q.RaiseDigestFloor(ctx, query.RaiseDigestFloorParams{
		Scope:         string(scope),
		WorkspaceKind: string(workspace.Kind),
		WorkspaceID:   workspace.ID,
		OpenID:        subject,
		Since:         at,
	})
}

func (s *Memories) DigestFloors(ctx context.Context, workspace plugin.Workspace, subjects []string) (agent.DigestFloors, error) {
	rows, err := s.q.DigestFloors(ctx, query.DigestFloorsParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Subjects: subjects})
	if err != nil {
		return agent.DigestFloors{}, fmt.Errorf("读取整理记忆的下限：%w", err)
	}
	off, err := s.q.OptedOutAmong(ctx, subjects)
	if err != nil {
		return agent.DigestFloors{}, fmt.Errorf("读取谁关闭了个人记忆：%w", err)
	}
	floors := agent.DigestFloors{People: map[string]time.Time{}, OptedOut: map[string]bool{}}
	for _, r := range rows {
		if agent.MemoryScope(r.Scope) == agent.GroupMemory {
			floors.Group = r.Since
		} else {
			floors.People[r.OpenID] = r.Since
		}
	}
	for _, id := range off {
		floors.OptedOut[id] = true
	}
	return floors, nil
}

func (s *Memories) MemoriesByID(ctx context.Context, ids []int64) ([]agent.Memory, error) {
	rows, err := s.q.MemoriesByID(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("按编号读取记忆：%w", err)
	}
	return memoriesOf(rows), nil
}

func (s *Memories) GlobalMemories(ctx context.Context) ([]agent.Memory, error) {
	rows, err := s.q.GlobalMemories(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取全局记忆：%w", err)
	}
	return memoriesOf(rows), nil
}

func (s *Memories) GroupMemories(ctx context.Context, workspace plugin.Workspace) ([]agent.Memory, error) {
	rows, err := s.q.WorkspaceMemories(ctx, query.WorkspaceMemoriesParams{WorkspaceKind: nonZero(string(workspace.Kind)), WorkspaceID: nonZero(workspace.ID)})
	if err != nil {
		return nil, fmt.Errorf("读取工作区的记忆：%w", err)
	}
	return memoriesOf(rows), nil
}

func (s *Memories) PersonMemories(ctx context.Context, subjects []string) ([]agent.Memory, error) {
	rows, err := s.q.PersonMemories(ctx, subjects)
	if err != nil {
		return nil, fmt.Errorf("读取个人记忆：%w", err)
	}
	return memoriesOf(rows), nil
}

func (s *Memories) ClearMemories(ctx context.Context, subject string, at time.Time) ([]agent.Memory, error) {
	var cleared []agent.Memory
	err := inTx(ctx, s.pool, func(q *query.Queries) error {
		rows, err := q.DeleteSubjectMemories(ctx, &subject)
		if err != nil {
			return err
		}
		cleared = memoriesOf(rows)
		return raiseFloor(ctx, q, agent.PersonMemory, plugin.Workspace{}, subject, at)
	})
	if err != nil {
		return nil, fmt.Errorf("清空个人记忆：%w", err)
	}
	return cleared, nil
}

func (s *Memories) OptOut(ctx context.Context, subject string, at time.Time) ([]agent.Memory, error) {
	var deleted []agent.Memory
	err := inTx(ctx, s.pool, func(q *query.Queries) error {
		if err := q.LockMemories(ctx, personLock(subject)); err != nil {
			return err
		}
		if err := q.InsertOptOut(ctx, query.InsertOptOutParams{OpenID: subject, CreatedAt: at}); err != nil {
			return err
		}
		rows, err := q.DeleteSubjectMemories(ctx, &subject)
		if err != nil {
			return err
		}
		deleted = memoriesOf(rows)
		if err := raiseFloor(ctx, q, agent.PersonMemory, plugin.Workspace{}, subject, at); err != nil {
			return err
		}
		return q.DeleteSpeakerIndex(ctx, subject)
	})
	if err != nil {
		return nil, fmt.Errorf("关闭个人记忆：%w", err)
	}
	return deleted, nil
}

func (s *Memories) OptIn(ctx context.Context, subject string, at time.Time) error {
	err := inTx(ctx, s.pool, func(q *query.Queries) error {
		if err := q.DeleteOptOut(ctx, subject); err != nil {
			return err
		}
		return raiseFloor(ctx, q, agent.PersonMemory, plugin.Workspace{}, subject, at)
	})
	if err != nil {
		return fmt.Errorf("开启个人记忆：%w", err)
	}
	return nil
}

func (s *Memories) OptedOut(ctx context.Context, subject string) (bool, error) {
	out, err := s.q.OptedOut(ctx, subject)
	if err != nil {
		return false, fmt.Errorf("读取是否关闭了个人记忆：%w", err)
	}
	return out, nil
}

func workspaceOf(m agent.Memory) (kind, id *string) {
	if m.Scope == agent.GlobalMemory {
		return nil, nil
	}
	return nonZero(string(m.Workspace.Kind)), nonZero(m.Workspace.ID)
}

type memoryRow = struct {
	ID            int64
	Scope         string
	WorkspaceKind *string
	WorkspaceID   *string
	SubjectOpenid *string
	Content       string
	AuthorOpenid  string
	AuthorName    string
	Source        string
	CreatedAt     time.Time
}

func memoriesOf[R ~memoryRow](rows []R) []agent.Memory {
	out := make([]agent.Memory, len(rows))
	for i, row := range rows {
		r := memoryRow(row)
		out[i] = agent.Memory{
			ID:         r.ID,
			Scope:      agent.MemoryScope(r.Scope),
			Subject:    deref(r.SubjectOpenid),
			Content:    r.Content,
			AuthorID:   r.AuthorOpenid,
			AuthorName: r.AuthorName,
			Source:     agent.MemorySource(r.Source),
			CreatedAt:  r.CreatedAt,
		}
		if r.WorkspaceKind != nil {
			out[i].Workspace = plugin.Workspace{Kind: plugin.WorkspaceKind(*r.WorkspaceKind), ID: deref(r.WorkspaceID)}
		}
	}
	return out
}
