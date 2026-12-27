package member

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/displayname"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type memoryMembers struct {
	port.WorkspaceMembers
	members []port.Member
}

func (m *memoryMembers) Member(_ context.Context, workspace plugin.Workspace, openid string) (port.Member, error) {
	for _, member := range m.members {
		if member.Workspace == workspace && member.OpenID == openid {
			return member, nil
		}
	}
	return port.Member{}, port.ErrNotFound
}

func (m *memoryMembers) MemberWorkspaces(_ context.Context, openid string, since time.Time) ([]port.Member, error) {
	var out []port.Member
	for _, member := range m.members {
		if member.OpenID == openid && member.SeenAt.After(since) {
			out = append(out, member)
		}
	}
	return out, nil
}

type noNames struct{ port.Names }

func (noNames) WorkspaceNames(context.Context, plugin.WorkspaceKind, []string) (map[string]port.WorkspaceName, error) {
	return nil, nil
}

type noDirectory struct{}

func (noDirectory) WorkspaceName(context.Context, plugin.Workspace) (string, error) {
	return "", errors.New("平台没有给出名字")
}

type switches struct {
	port.PluginAccess
	set []plugin.Workspace
}

func (s *switches) AccessState(context.Context, plugin.Workspace, string) (accessrules.State, error) {
	return accessrules.State{}, nil
}

func (s *switches) SetWorkspacePlugin(_ context.Context, workspace plugin.Workspace, _ string, _ bool, _ string, _ time.Time) error {
	s.set = append(s.set, workspace)
	return nil
}

func TestAWebCallerGetsAdminRightsSeenWithinSevenDaysAndSeesOnlyGroupsSpokenInWithinThirtyDaysAndTheirOwnPrivateChatWhileASuperUserEntersAnyPrivateChat(t *testing.T) {
	ctx := t.Context()
	now := time.Now()
	group := func(id string) plugin.Workspace { return plugin.Workspace{Kind: plugin.Group, ID: id} }
	private := func(id string) plugin.Workspace { return plugin.Workspace{Kind: plugin.Private, ID: id} }
	day := 24 * time.Hour
	store := &memoryMembers{members: []port.Member{
		{Workspace: group("fresh"), OpenID: "u", Role: plugin.RoleAdmin, SeenAt: now.Add(-6 * day)},
		{Workspace: group("stale"), OpenID: "u", Role: plugin.RoleOwner, SeenAt: now.Add(-8 * day)},
		{Workspace: group("gone"), OpenID: "u", Role: plugin.RoleOwner, SeenAt: now.Add(-31 * day)},
		{Workspace: group("others"), OpenID: "v", Role: plugin.RoleMember, SeenAt: now.Add(-time.Hour)},
	}}
	logger := slog.New(slog.DiscardHandler)
	s := New(Deps{Members: store, Names: noNames{}, Resolver: displayname.NewResolver(noNames{}, noDirectory{}, logger), SuperUsers: []string{"root"}, Logger: logger})
	echo := plugin.Descriptor{ID: "echo", Name: "回声", Summary: "原样回复", Help: "# 回声", Workspaces: []plugin.WorkspaceKind{plugin.Group, plugin.Private}, SwitchPermission: plugin.WorkspaceAdmin}
	toggles := &switches{}
	access := pluginaccess.New(pluginaccess.Deps{Installed: accessrules.NewInstalled([]plugin.Descriptor{echo}, nil), Store: toggles, Logger: logger})
	switchEcho := func(openid string, workspace plugin.Workspace) error {
		actor, err := s.Caller(ctx, openid, workspace)
		if err != nil {
			return err
		}
		_, err = access.Switch(ctx, workspace, actor, "echo", true)
		return err
	}

	if err := switchEcho("u", group("fresh")); err != nil {
		t.Fatalf("an admin seen 6 days ago switching a plugin = %v, want it allowed", err)
	}
	if err := switchEcho("u", group("stale")); !errors.As(err, new(*plugin.Denied)) {
		t.Fatalf("an owner last seen 8 days ago switching a plugin = %v, want a permission denial", err)
	}
	for _, w := range []plugin.Workspace{group("gone"), group("others"), private("v")} {
		if err := switchEcho("u", w); !errors.Is(err, ErrNotVisible) {
			t.Fatalf("u switching a plugin in %+v = %v, want %v", w, err, ErrNotVisible)
		}
	}
	if err := switchEcho("root", private("u")); err != nil {
		t.Fatalf("a super user switching a plugin in someone else's private chat = %v, want it allowed", err)
	}
	if err := switchEcho("u", private("u")); err != nil {
		t.Fatalf("u switching a plugin in their own private chat = %v, want it allowed", err)
	}
	if err := switchEcho("root", group("others")); err != nil {
		t.Fatalf("a super user switching a plugin in a group they never spoke in = %v, want it allowed", err)
	}
	if want := []plugin.Workspace{group("fresh"), private("u"), private("u"), group("others")}; !slices.Equal(toggles.set, want) {
		t.Fatalf("plugins switched in %v, want only %v", toggles.set, want)
	}

	workspaces, err := s.Workspaces(ctx, "u")
	if err != nil {
		t.Fatal(err)
	}
	var listed []plugin.Workspace
	for _, ws := range workspaces {
		listed = append(listed, ws.Workspace)
	}
	if want := []plugin.Workspace{private("u"), group("fresh"), group("stale")}; !slices.Equal(listed, want) {
		t.Fatalf("u sees %v, want %v", listed, want)
	}
}
