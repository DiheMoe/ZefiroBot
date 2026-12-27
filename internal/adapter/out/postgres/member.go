package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type WorkspaceMembers struct {
	q *query.Queries
}

func NewWorkspaceMembers(pool *pgxpool.Pool) *WorkspaceMembers {
	return &WorkspaceMembers{q: query.New(pool)}
}

func (m *WorkspaceMembers) SaveMember(ctx context.Context, member port.Member, unchangedSince time.Time) error {
	err := m.q.SaveWorkspaceMember(ctx, query.SaveWorkspaceMemberParams{
		WorkspaceKind:  string(member.Workspace.Kind),
		WorkspaceID:    member.Workspace.ID,
		OpenID:         member.OpenID,
		Role:           string(member.Role),
		SeenAt:         member.SeenAt,
		UnchangedSince: unchangedSince,
	})
	if err != nil {
		return fmt.Errorf("记下群成员的角色：%w", err)
	}
	return nil
}

func (m *WorkspaceMembers) Member(ctx context.Context, workspace plugin.Workspace, openid string) (port.Member, error) {
	r, err := m.q.WorkspaceMember(ctx, query.WorkspaceMemberParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, OpenID: openid})
	if err != nil {
		return port.Member{}, mapNotFound(err, "读取群成员的角色")
	}
	return port.Member{Workspace: workspace, OpenID: openid, Role: plugin.Role(r.Role), SeenAt: r.LastSeenAt}, nil
}

func (m *WorkspaceMembers) MemberWorkspaces(ctx context.Context, openid string, since time.Time) ([]port.Member, error) {
	rows, err := m.q.MemberWorkspaces(ctx, query.MemberWorkspacesParams{OpenID: openid, Since: since})
	if err != nil {
		return nil, fmt.Errorf("列出一个人说过话的工作区：%w", err)
	}
	members := make([]port.Member, len(rows))
	for i, r := range rows {
		members[i] = port.Member{
			Workspace: plugin.Workspace{Kind: plugin.WorkspaceKind(r.WorkspaceKind), ID: r.WorkspaceID},
			OpenID:    openid,
			Role:      plugin.Role(r.Role),
			SeenAt:    r.LastSeenAt,
		}
	}
	return members, nil
}

func (m *WorkspaceMembers) ActiveWorkspaces(ctx context.Context, since time.Time) ([]plugin.Workspace, error) {
	ids, err := m.q.ActiveWorkspaces(ctx, query.ActiveWorkspacesParams{WorkspaceKind: string(plugin.Group), Since: since})
	if err != nil {
		return nil, fmt.Errorf("列出有人说过话的工作区：%w", err)
	}
	workspaces := make([]plugin.Workspace, len(ids))
	for i, id := range ids {
		workspaces[i] = plugin.Workspace{Kind: plugin.Group, ID: id}
	}
	return workspaces, nil
}

func (m *WorkspaceMembers) People(ctx context.Context, search string, offset, limit int) ([]port.Person, error) {
	rows, err := m.q.People(ctx, query.PeopleParams{Search: search, Skip: int32(offset), MaxRows: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("列出见过的人：%w", err)
	}
	people := make([]port.Person, len(rows))
	for i, r := range rows {
		people[i] = port.Person{OpenID: r.ID, Nickname: r.Nickname, GroupCount: int(r.GroupCount), SeenAt: seenAt(r.LastSeenAt), HasAccount: r.HasAccount, Banned: r.Banned}
	}
	return people, nil
}

func (m *WorkspaceMembers) GroupPeople(ctx context.Context, group plugin.Workspace, search string, limit int) ([]port.Person, error) {
	rows, err := m.q.GroupPeople(ctx, query.GroupPeopleParams{WorkspaceKind: string(group.Kind), WorkspaceID: group.ID, Search: search, MaxRows: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("在一个群里找人：%w", err)
	}
	people := make([]port.Person, len(rows))
	for i, r := range rows {
		people[i] = port.Person{OpenID: r.OpenID, Nickname: r.Nickname, Role: plugin.Role(r.Role), SeenAt: r.LastSeenAt}
	}
	return people, nil
}

func (m *WorkspaceMembers) Person(ctx context.Context, openid string) (port.Person, error) {
	r, err := m.q.Person(ctx, openid)
	if err != nil {
		return port.Person{}, fmt.Errorf("读取一个人的记录：%w", err)
	}
	return port.Person{OpenID: openid, Nickname: r.Nickname, GroupCount: int(r.GroupCount), SeenAt: seenAt(r.LastSeenAt), HasAccount: r.HasAccount, Banned: r.Banned}, nil
}

func (m *WorkspaceMembers) Banned(ctx context.Context, openid string) (bool, error) {
	banned, err := m.q.Banned(ctx, openid)
	if err != nil {
		return false, fmt.Errorf("读取封禁：%w", err)
	}
	return banned, nil
}

func (m *WorkspaceMembers) SetBanned(ctx context.Context, openid string, banned bool, by string, at time.Time) error {
	var err error
	if banned {
		err = m.q.BanUser(ctx, query.BanUserParams{OpenID: openid, ActorOpenid: by, BannedAt: at})
	} else {
		err = m.q.UnbanUser(ctx, openid)
	}
	if err != nil {
		return fmt.Errorf("保存封禁：%w", err)
	}
	return nil
}

// sqlc 给聚合出来的 last_seen_at 的类型是 any，没有记录时它是 nil，所以不检查断言的结果。
func seenAt(v any) time.Time {
	t, _ := v.(time.Time)
	return t
}

var _ port.WorkspaceMembers = (*WorkspaceMembers)(nil)
