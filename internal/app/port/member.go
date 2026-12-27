package port

import (
	"context"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// SeenAt 是最后一次写下这一行的时间，角色没变时最多每小时写一次，所以它可能比最后一条消息早将近一小时。
type Member struct {
	Workspace plugin.Workspace
	OpenID    string
	Role      plugin.Role
	SeenAt    time.Time
}

// GroupCount 只算记下他说过话的群，SeenAt 为零值表示一个也没有。
type Person struct {
	OpenID     string
	Nickname   string
	Role       plugin.Role
	GroupCount int
	SeenAt     time.Time
	HasAccount bool
	Banned     bool
}

type WorkspaceMembers interface {
	// SaveMember 在存着的角色和 m 相同、而且是 unchangedSince 以后写下的时候什么也不写。
	SaveMember(ctx context.Context, m Member, unchangedSince time.Time) error
	// 没有记下这个人时返回 ErrNotFound。
	Member(ctx context.Context, workspace plugin.Workspace, openid string) (Member, error)
	MemberWorkspaces(ctx context.Context, openid string, since time.Time) ([]Member, error)
	ActiveWorkspaces(ctx context.Context, since time.Time) ([]plugin.Workspace, error)
	People(ctx context.Context, search string, offset, limit int) ([]Person, error)
	// GroupPeople 按最近发言的先后排，返回的 Person 里只有 OpenID、Nickname、Role 和 SeenAt 有值，SeenAt 是他在这个群里的。
	GroupPeople(ctx context.Context, group plugin.Workspace, search string, limit int) ([]Person, error)
	// 没有这个人的记录时不返回 ErrNotFound，返回的 Person 里只有 OpenID 和 Banned 有意义。
	Person(ctx context.Context, openid string) (Person, error)
	Banned(ctx context.Context, openid string) (bool, error)
	SetBanned(ctx context.Context, openid string, banned bool, by string, at time.Time) error
}
