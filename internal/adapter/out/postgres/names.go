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

type Names struct {
	q *query.Queries
}

func NewNames(pool *pgxpool.Pool) *Names {
	return &Names{q: query.New(pool)}
}

func (n *Names) SaveMemberNickname(ctx context.Context, openid, nickname string, at time.Time) error {
	err := n.q.SaveMemberNickname(ctx, query.SaveMemberNicknameParams{OpenID: openid, Nickname: nickname, UpdatedAt: at})
	if err != nil {
		return fmt.Errorf("保存群成员的昵称：%w", err)
	}
	return nil
}

func (n *Names) MemberNicknames(ctx context.Context, openids []string) (map[string]string, error) {
	rows, err := n.q.MemberNicknames(ctx, openids)
	if err != nil {
		return nil, fmt.Errorf("读取群成员的昵称：%w", err)
	}
	nicknames := make(map[string]string, len(rows))
	for _, r := range rows {
		nicknames[r.OpenID] = r.Nickname
	}
	return nicknames, nil
}

func (n *Names) SaveMemberAvatar(ctx context.Context, openid, url string, at time.Time) error {
	err := n.q.SaveMemberAvatar(ctx, query.SaveMemberAvatarParams{OpenID: openid, Url: url, UpdatedAt: at})
	if err != nil {
		return fmt.Errorf("保存用户的头像：%w", err)
	}
	return nil
}

func (n *Names) MemberAvatars(ctx context.Context, openids []string) (map[string]string, error) {
	rows, err := n.q.MemberAvatars(ctx, openids)
	if err != nil {
		return nil, fmt.Errorf("读取用户的头像：%w", err)
	}
	avatars := make(map[string]string, len(rows))
	for _, r := range rows {
		avatars[r.OpenID] = r.Url
	}
	return avatars, nil
}

func (n *Names) SaveWorkspaceName(ctx context.Context, workspace plugin.Workspace, name string, at time.Time) error {
	err := n.q.SaveWorkspaceName(ctx, query.SaveWorkspaceNameParams{
		WorkspaceKind: string(workspace.Kind),
		WorkspaceID:   workspace.ID,
		Name:          name,
		FetchedAt:     at,
	})
	if err != nil {
		return fmt.Errorf("保存工作区的名字：%w", err)
	}
	return nil
}

func (n *Names) WorkspaceNames(ctx context.Context, kind plugin.WorkspaceKind, ids []string) (map[string]port.WorkspaceName, error) {
	rows, err := n.q.WorkspaceNames(ctx, query.WorkspaceNamesParams{WorkspaceKind: string(kind), WorkspaceIds: ids})
	if err != nil {
		return nil, fmt.Errorf("读取工作区的名字：%w", err)
	}
	names := make(map[string]port.WorkspaceName, len(rows))
	for _, r := range rows {
		names[r.WorkspaceID] = port.WorkspaceName{Name: r.Name, At: r.FetchedAt}
	}
	return names, nil
}

var _ port.Names = (*Names)(nil)
