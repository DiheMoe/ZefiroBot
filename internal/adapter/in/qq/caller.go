package qq

import (
	"context"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/event"

	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type callerKey struct{}

type caller struct {
	workspace plugin.Workspace
	actor     plugin.Actor
}

func identify(members *member.Service) zerino.Middleware {
	return func(next zerino.Handler) zerino.Handler {
		return func(c *zerino.Ctx) error {
			sender, origin := event.SenderOf(c.Event()), c.Origin()
			var workspace plugin.Workspace
			var role plugin.Role
			switch {
			case sender == "":
				return next(c)
			case origin.GroupOpenID != "":
				workspace, role = plugin.Workspace{Kind: plugin.Group, ID: origin.GroupOpenID}, roleOf(c.Event())
			case origin.UserOpenID != "":
				workspace = plugin.PrivateWorkspace(origin.UserOpenID)
			default:
				return next(c)
			}
			actor, banned := members.Speaker(c, sender, role)
			if banned {
				return nil
			}
			return next(c.WithContext(context.WithValue(c, callerKey{}, caller{workspace: workspace, actor: actor})))
		}
	}
}

func callerOf(c *zerino.Ctx) (plugin.Workspace, plugin.Actor, bool) {
	who, ok := c.Value(callerKey{}).(caller)
	return who.workspace, who.actor, ok
}

// 群里拿不到角色或者角色不认识时按普通成员算，宁可少给权限。
func roleOf(ev event.Event) plugin.Role {
	m, ok := event.MessageOf(ev)
	if !ok {
		return plugin.RoleMember
	}
	switch m.Author.MemberRole {
	case event.RoleOwner:
		return plugin.RoleOwner
	case event.RoleAdmin:
		return plugin.RoleAdmin
	}
	return plugin.RoleMember
}

func workspaceLabel(workspace plugin.Workspace) string {
	if workspace.Kind == plugin.Group {
		return "本群"
	}
	return "这个私聊"
}

func kindLabel(kind plugin.WorkspaceKind) string {
	if kind == plugin.Group {
		return "群聊"
	}
	return "私聊"
}
