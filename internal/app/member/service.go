package member

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/displayname"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// 角色没变时最多每小时写一次，否则每条群消息都是一次写入。
	refreshEvery = time.Hour
	// 平台不让查群成员的角色，只能从群消息里看到。
	// 记下的角色 7 天内看到过才算数，管理员被撤掉以后最多还能在网页上管这个群 7 天。
	RoleValidFor     = 7 * 24 * time.Hour
	VisibleFor       = 30 * 24 * time.Hour
	nameLookupBudget = 3 * time.Second
	avatarBytes      = 512
)

var (
	ErrNotVisible   = refusal.New(refusal.NotFound, "群聊或私聊不存在，或你没有权限查看")
	ErrBanSuperUser = refusal.New(refusal.Invalid, "不能封禁超级用户")
)

type Deps struct {
	Members          port.WorkspaceMembers
	Names            port.Names
	Resolver         *displayname.Resolver
	SuperUsers       []string
	AvatarHostSuffix string
	Logger           *slog.Logger
}

type Service struct {
	d                   Deps
	warnedAvatarReasons sync.Map
}

func New(d Deps) *Service {
	return &Service{d: d}
}

func (s *Service) SeeMessage(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, nickname, avatar string) error {
	var errs []error
	if err := s.seeAvatar(ctx, actor.ID, avatar); err != nil {
		errs = append(errs, fmt.Errorf("记下头像：%w", err))
	}
	if workspace.Kind != plugin.Group {
		return errors.Join(errs...)
	}
	if err := s.seeNickname(ctx, actor.ID, nickname); err != nil {
		errs = append(errs, fmt.Errorf("记下群昵称：%w", err))
	}
	now := time.Now()
	if err := s.d.Members.SaveMember(ctx, port.Member{Workspace: workspace, OpenID: actor.ID, Role: actor.Role, SeenAt: now}, now.Add(-refreshEvery)); err != nil {
		errs = append(errs, fmt.Errorf("记下群里的角色：%w", err))
	}
	return errors.Join(errs...)
}

func (s *Service) seeNickname(ctx context.Context, openid, nickname string) error {
	nickname = displayname.Clean(nickname)
	if nickname == "" {
		return nil
	}
	return s.d.Names.SaveMemberNickname(ctx, openid, nickname, time.Now())
}

func (s *Service) seeAvatar(ctx context.Context, openid, avatar string) error {
	if avatar == "" {
		return nil
	}
	if host, reason := checkAvatar(avatar, s.d.AvatarHostSuffix); reason != "" {
		// 平台给的头像地址没有核实过，每种原因每个进程提示一次，用来发现规则和真实的地址对不上。
		// 地址里可能有完整的 openid，所以日志里只写主机名和原因。
		if _, seen := s.warnedAvatarReasons.LoadOrStore(reason, true); !seen {
			s.d.Logger.WarnContext(ctx, "没有记下不认识的头像地址，同样的原因这个进程只提示一次", "host", host, "reason", reason)
		}
		return nil
	}
	return s.d.Names.SaveMemberAvatar(ctx, openid, avatar, time.Now())
}

// 比较的是 u.Host 而不是 u.Hostname()，所以带端口的地址都不收。
func checkAvatar(raw, hostSuffix string) (host, reason string) {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", "parse"
	case len(raw) > avatarBytes:
		return u.Host, "length"
	case u.Scheme != "https":
		return u.Host, "scheme"
	case u.User != nil:
		return u.Host, "userinfo"
	case !strings.HasSuffix(u.Host, hostSuffix):
		return u.Host, "host"
	}
	return u.Host, ""
}

func (s *Service) Self(openid string) (plugin.Workspace, plugin.Actor) {
	return plugin.PrivateWorkspace(openid), plugin.Actor{ID: openid, SuperUser: s.superUser(openid)}
}

func (s *Service) superUser(openid string) bool {
	return slices.Contains(s.d.SuperUsers, openid)
}

func (s *Service) GroupPeople(ctx context.Context, group plugin.Workspace, search string, limit int) ([]port.Person, error) {
	return s.d.Members.GroupPeople(ctx, group, search, limit)
}

type SuperUser struct {
	s     *Service
	actor plugin.Actor
}

func (s *Service) SuperUser(actor plugin.Actor) (*SuperUser, error) {
	if err := plugin.Require(plugin.SuperUserOnly, plugin.Workspace{}, actor); err != nil {
		return nil, err
	}
	return &SuperUser{s: s, actor: actor}, nil
}

// 超级用户总是不算被封禁，ZEFIRO_SUPER_USERS 后来加上的人以前被封禁过也一样。
func (s *Service) Banned(ctx context.Context, openid string) (bool, error) {
	if s.superUser(openid) {
		return false, nil
	}
	return s.d.Members.Banned(ctx, openid)
}

// 查不出有没有被封禁时当成没有，否则数据库出问题时机器人对谁都不回复。
func (s *Service) Speaker(ctx context.Context, openid string, role plugin.Role) (actor plugin.Actor, banned bool) {
	banned, err := s.Banned(ctx, openid)
	if err != nil {
		s.d.Logger.WarnContext(ctx, "查不出说话的人有没有被封禁，照常处理", "openid", plugin.ShortID(openid), "error", err)
	}
	return plugin.Actor{ID: openid, Role: role, SuperUser: s.superUser(openid)}, banned
}

func (su *SuperUser) Ban(ctx context.Context, openid string, banned bool) error {
	if banned && su.s.superUser(openid) {
		return ErrBanSuperUser
	}
	if err := su.s.d.Members.SetBanned(ctx, openid, banned, su.actor.ID, time.Now()); err != nil {
		return err
	}
	msg := "超级用户解封了一个人"
	if banned {
		msg = "超级用户封禁了一个人"
	}
	su.s.d.Logger.InfoContext(ctx, msg, "actor_openid", plugin.ShortID(su.actor.ID), "openid", plugin.ShortID(openid))
	return nil
}

// 网页账号用单聊 openid 标识，实测它和群成员 openid 相同，所以 Caller 和 groups 直接拿它当群成员的编号查角色。
func (s *Service) Caller(ctx context.Context, openid string, workspace plugin.Workspace) (plugin.Actor, error) {
	self, actor := s.Self(openid)
	switch workspace.Kind {
	case plugin.Private:
		if workspace != self && !actor.SuperUser {
			return plugin.Actor{}, ErrNotVisible
		}
		return actor, nil
	case plugin.Group:
		m, err := s.d.Members.Member(ctx, workspace, openid)
		if err != nil && !errors.Is(err, port.ErrNotFound) {
			return plugin.Actor{}, err
		}
		now := time.Now()
		visible := err == nil && now.Sub(m.SeenAt) < VisibleFor
		if !visible && !actor.SuperUser {
			return plugin.Actor{}, ErrNotVisible
		}
		actor.Role = plugin.RoleMember
		if visible {
			actor.Role = effectiveRole(m, now)
		}
		return actor, nil
	}
	return plugin.Actor{}, ErrNotVisible
}

func effectiveRole(m port.Member, now time.Time) plugin.Role {
	if now.Sub(m.SeenAt) < RoleValidFor {
		return m.Role
	}
	return plugin.RoleMember
}

// SeenAt 为零值表示这是私聊，或者没有取到他在这个群里的记录，因为 Workspaces 只取最近 VisibleFor 的记录。
type VisibleWorkspace struct {
	Workspace plugin.Workspace
	Name      string
	Actor     plugin.Actor
	SeenAt    time.Time
}

func (s *Service) groups(ctx context.Context, openid string, since, now time.Time) ([]VisibleWorkspace, error) {
	seen, err := s.d.Members.MemberWorkspaces(ctx, openid, since)
	if err != nil {
		return nil, err
	}
	_, actor := s.Self(openid)
	var groups []VisibleWorkspace
	for _, m := range seen {
		in := actor
		in.Role = effectiveRole(m, now)
		groups = append(groups, VisibleWorkspace{Workspace: m.Workspace, Actor: in, SeenAt: m.SeenAt})
	}
	return groups, nil
}

func (s *Service) Workspaces(ctx context.Context, openid string) ([]VisibleWorkspace, error) {
	now := time.Now()
	self, actor := s.Self(openid)
	groups, err := s.groups(ctx, openid, now.Add(-VisibleFor), now)
	if err != nil {
		return nil, err
	}
	if actor.SuperUser {
		active, err := s.d.Members.ActiveWorkspaces(ctx, now.Add(-VisibleFor))
		if err != nil {
			return nil, err
		}
		in := actor
		in.Role = plugin.RoleMember
		for _, w := range active {
			if !slices.ContainsFunc(groups, func(g VisibleWorkspace) bool { return g.Workspace == w }) {
				groups = append(groups, VisibleWorkspace{Workspace: w, Actor: in})
			}
		}
	}
	if err := s.name(ctx, groups, now); err != nil {
		return nil, err
	}
	return append([]VisibleWorkspace{{Workspace: self, Actor: actor}}, groups...), nil
}

func (s *Service) name(ctx context.Context, groups []VisibleWorkspace, now time.Time) error {
	ids := make([]string, len(groups))
	for i, g := range groups {
		ids[i] = g.Workspace.ID
	}
	found, err := s.GroupNames(ctx, ids, now)
	if err != nil {
		return err
	}
	for i, g := range groups {
		groups[i].Name = found[g.Workspace.ID]
	}
	return nil
}

func (s *Service) GroupNames(ctx context.Context, ids []string, now time.Time) (map[string]string, error) {
	return s.d.Resolver.WorkspaceNames(ctx, plugin.Group, ids, now, nameLookupBudget)
}

func (s *Service) Nickname(ctx context.Context, openid string) (string, error) {
	found, err := s.d.Names.MemberNicknames(ctx, []string{openid})
	return found[openid], err
}

func (s *Service) Avatar(ctx context.Context, openid string) (string, error) {
	found, err := s.d.Names.MemberAvatars(ctx, []string{openid})
	return found[openid], err
}

type Person struct {
	port.Person
	SuperUser bool
	Avatar    string
}

func (su *SuperUser) People(ctx context.Context, search string, offset, limit int) (people []Person, more bool, err error) {
	found, err := su.s.d.Members.People(ctx, search, offset, limit+1)
	if err != nil {
		return nil, false, err
	}
	more = len(found) > limit
	people = make([]Person, min(len(found), limit))
	openids := make([]string, len(people))
	for i := range people {
		people[i] = Person{Person: found[i], SuperUser: su.s.superUser(found[i].OpenID)}
		openids[i] = found[i].OpenID
	}
	avatars, err := su.s.d.Names.MemberAvatars(ctx, openids)
	if err != nil {
		return nil, false, err
	}
	for i := range people {
		people[i].Avatar = avatars[people[i].OpenID]
	}
	return people, more, nil
}

type PersonDetail struct {
	Person
	Groups []VisibleWorkspace
}

func (su *SuperUser) Person(ctx context.Context, openid string) (PersonDetail, error) {
	p, err := su.s.d.Members.Person(ctx, openid)
	if err != nil {
		return PersonDetail{}, err
	}
	now := time.Now()
	groups, err := su.s.groups(ctx, openid, time.Time{}, now)
	if err != nil {
		return PersonDetail{}, err
	}
	if err := su.s.name(ctx, groups, now); err != nil {
		return PersonDetail{}, err
	}
	avatar, err := su.s.Avatar(ctx, openid)
	if err != nil {
		return PersonDetail{}, err
	}
	return PersonDetail{Person: Person{Person: p, SuperUser: su.s.superUser(openid), Avatar: avatar}, Groups: groups}, nil
}
