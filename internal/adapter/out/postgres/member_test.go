package postgres

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestAMemberIsRewrittenOnlyWhenTheRoleChangesOrTheRecordIsStaleAndOnlyRecentWorkspacesAreListed(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	store := NewWorkspaceMembers(pool)
	group := func(id string) plugin.Workspace { return plugin.Workspace{Kind: plugin.Group, ID: id} }
	start := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	see := func(workspace plugin.Workspace, openid string, role plugin.Role, at time.Time) {
		t.Helper()
		if err := store.SaveMember(ctx, port.Member{Workspace: workspace, OpenID: openid, Role: role, SeenAt: at}, at.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	member := func(workspace plugin.Workspace, openid string) port.Member {
		t.Helper()
		m, err := store.Member(ctx, workspace, openid)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	see(group("g"), "u", plugin.RoleAdmin, start)
	see(group("g"), "u", plugin.RoleAdmin, start.Add(30*time.Minute))
	if m := member(group("g"), "u"); m.Role != plugin.RoleAdmin || !m.SeenAt.Equal(start) {
		t.Fatalf("after the same role half an hour later = %+v, want the first record left as written", m)
	}
	see(group("g"), "u", plugin.RoleMember, start.Add(40*time.Minute))
	if m := member(group("g"), "u"); m.Role != plugin.RoleMember || !m.SeenAt.Equal(start.Add(40*time.Minute)) {
		t.Fatalf("after a changed role = %+v, want it written at once", m)
	}
	see(group("g"), "u", plugin.RoleMember, start.Add(2*time.Hour))
	if m := member(group("g"), "u"); !m.SeenAt.Equal(start.Add(2 * time.Hour)) {
		t.Fatalf("after the same role over an hour later = %+v, want the time it was seen moved on", m)
	}
	if _, err := store.Member(ctx, group("g"), "nobody"); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("Member of someone never seen = %v, want ErrNotFound", err)
	}

	see(group("old"), "u", plugin.RoleOwner, start.Add(-31*24*time.Hour))
	see(group("busy"), "v", plugin.RoleMember, start.Add(3*time.Hour))
	since := start.Add(-30 * 24 * time.Hour)
	seen, err := store.MemberWorkspaces(ctx, "u", since)
	if err != nil || len(seen) != 1 || seen[0].Workspace != group("g") || seen[0].Role != plugin.RoleMember {
		t.Fatalf("MemberWorkspaces = %+v, %v, want only the group u spoke in within 30 days", seen, err)
	}
	active, err := store.ActiveWorkspaces(ctx, since)
	if want := []plugin.Workspace{group("busy"), group("g")}; err != nil || !slices.Equal(active, want) {
		t.Fatalf("ActiveWorkspaces = %v, %v, want %v", active, err, want)
	}
}

func TestABannedUserStaysBannedUntilTheBanIsLiftedAndIsListedAmongPeopleAlthoughNeverSeenInAGroup(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	store := NewWorkspaceMembers(pool)
	banned := func(id string) bool {
		t.Helper()
		b, err := store.Banned(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, id := range []string{"u1", "u2"} {
		if err := store.SetBanned(ctx, id, true, "root", time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	if !banned("u1") || !banned("u2") || banned("u3") {
		t.Fatalf("banned: u1 %v, u2 %v, u3 %v, want only the two who were banned", banned("u1"), banned("u2"), banned("u3"))
	}
	people, err := store.People(ctx, "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(people, []port.Person{{OpenID: "u1", Banned: true}, {OpenID: "u2", Banned: true}}) {
		t.Fatalf("people = %+v, want both banned users listed although they never spoke in a group", people)
	}
	if err := store.SetBanned(ctx, "u1", false, "root", time.Now()); err != nil {
		t.Fatal(err)
	}
	if banned("u1") || !banned("u2") {
		t.Fatalf("after lifting u1's ban: u1 %v, u2 %v, want only u2 still banned", banned("u1"), banned("u2"))
	}
}

func TestLookingForSomeoneInAGroupFindsOnlyPeopleSeenInThatGroupWithTheirRoleThere(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	store, names := NewWorkspaceMembers(pool), NewNames(pool)
	now := time.Now().Truncate(time.Second)
	for _, p := range []struct {
		group, openid, nickname string
		role                    plugin.Role
	}{
		{"g", "ABCD1234", "小红", plugin.RoleAdmin},
		{"other", "ABCD1234", "小红", plugin.RoleMember},
		{"g", "EEEE5678", "小明", plugin.RoleMember},
		{"other", "FFFF9999", "小红", plugin.RoleOwner},
	} {
		m := port.Member{Workspace: plugin.Workspace{Kind: plugin.Group, ID: p.group}, OpenID: p.openid, Role: p.role, SeenAt: now}
		if err := errors.Join(store.SaveMember(ctx, m, now), names.SaveMemberNickname(ctx, p.openid, p.nickname, now)); err != nil {
			t.Fatal(err)
		}
	}

	for _, search := range []string{"小红", "abcd"} {
		found, err := store.GroupPeople(ctx, plugin.Workspace{Kind: plugin.Group, ID: "g"}, search, 10)
		for i := range found {
			found[i].SeenAt = found[i].SeenAt.In(now.Location())
		}
		if want := []port.Person{{OpenID: "ABCD1234", Nickname: "小红", Role: plugin.RoleAdmin, SeenAt: now}}; err != nil || !slices.Equal(found, want) {
			t.Fatalf("GroupPeople(%q) = %+v, %v, want %+v", search, found, err, want)
		}
	}
}
