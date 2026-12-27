package port

import (
	"context"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type WorkspaceName struct {
	Name string
	At   time.Time
}

type Names interface {
	// SaveMemberNickname 和 SaveMemberAvatar 在存着的相同时什么也不写，否则每条消息都是一次写入。
	SaveMemberNickname(ctx context.Context, openid, nickname string, at time.Time) error
	MemberNicknames(ctx context.Context, openids []string) (map[string]string, error)
	SaveMemberAvatar(ctx context.Context, openid, url string, at time.Time) error
	MemberAvatars(ctx context.Context, openids []string) (map[string]string, error)
	SaveWorkspaceName(ctx context.Context, workspace plugin.Workspace, name string, at time.Time) error
	WorkspaceNames(ctx context.Context, kind plugin.WorkspaceKind, ids []string) (map[string]WorkspaceName, error)
}

type WorkspaceDirectory interface {
	// 平台没有给出名字时返回错误。
	WorkspaceName(ctx context.Context, workspace plugin.Workspace) (string, error)
}

type BotProfile interface {
	// 平台没有给出头像时返回错误。
	BotAvatar(ctx context.Context) (url string, err error)
}
