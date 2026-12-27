package memory

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func (m *fakeStore) SaveMemory(_ context.Context, mem agentrules.Memory, replace int64, check func([]agentrules.Memory, bool) error) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var group []agentrules.Memory
	for _, g := range m.memories {
		if g.Scope == mem.Scope && g.Subject == mem.Subject && (g.Scope == agentrules.PersonMemory || g.Workspace == mem.Workspace) {
			group = append(group, g)
		}
	}
	if err := check(group, m.optedOut[mem.Subject]); err != nil {
		return 0, err
	}
	m.memories = slices.DeleteFunc(m.memories, func(g agentrules.Memory) bool { return g.ID == replace })
	m.lastMemoryID++
	mem.ID = m.lastMemoryID
	m.memories = append(m.memories, mem)
	return mem.ID, nil
}

type floorKey struct {
	scope     agentrules.MemoryScope
	workspace plugin.Workspace
	subject   string
}

func (m *fakeStore) raiseFloorLocked(key floorKey, at time.Time) {
	if at.After(m.floors[key]) {
		m.floors[key] = at
	}
}

func (m *fakeStore) DeleteMemory(_ context.Context, id int64, at time.Time) (agentrules.Memory, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.memories, func(g agentrules.Memory) bool { return g.ID == id })
	if i < 0 {
		return agentrules.Memory{}, port.ErrNotFound
	}
	deleted := m.memories[i]
	m.memories = slices.Delete(m.memories, i, i+1)
	switch deleted.Scope {
	case agentrules.PersonMemory:
		m.raiseFloorLocked(floorKey{deleted.Scope, plugin.Workspace{}, deleted.Subject}, at)
	case agentrules.GroupMemory:
		m.raiseFloorLocked(floorKey{deleted.Scope, deleted.Workspace, ""}, at)
	}
	return deleted, nil
}

func (m *fakeStore) DigestFloors(_ context.Context, workspace plugin.Workspace, subjects []string) (agentrules.DigestFloors, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	floors := agentrules.DigestFloors{Group: m.floors[floorKey{agentrules.GroupMemory, workspace, ""}], People: map[string]time.Time{}, OptedOut: map[string]bool{}}
	for _, id := range subjects {
		floors.People[id] = m.floors[floorKey{agentrules.PersonMemory, plugin.Workspace{}, id}]
		floors.OptedOut[id] = m.optedOut[id]
	}
	return floors, nil
}

func (m *fakeStore) memoriesWhere(keep func(agentrules.Memory) bool) []agentrules.Memory {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []agentrules.Memory
	for _, g := range m.memories {
		if keep(g) {
			out = append(out, g)
		}
	}
	return out
}

func (m *fakeStore) MemoriesByID(_ context.Context, ids []int64) ([]agentrules.Memory, error) {
	return m.memoriesWhere(func(g agentrules.Memory) bool { return slices.Contains(ids, g.ID) }), nil
}

func (m *fakeStore) GlobalMemories(context.Context) ([]agentrules.Memory, error) {
	return m.memoriesWhere(func(g agentrules.Memory) bool { return g.Scope == agentrules.GlobalMemory }), nil
}

func (m *fakeStore) GroupMemories(_ context.Context, workspace plugin.Workspace) ([]agentrules.Memory, error) {
	return m.memoriesWhere(func(g agentrules.Memory) bool {
		return g.Scope == agentrules.GroupMemory && g.Workspace == workspace
	}), nil
}

func (m *fakeStore) PersonMemories(_ context.Context, subjects []string) ([]agentrules.Memory, error) {
	return m.memoriesWhere(func(g agentrules.Memory) bool {
		return g.Scope == agentrules.PersonMemory && slices.Contains(subjects, g.Subject)
	}), nil
}

func (m *fakeStore) ClearMemories(_ context.Context, subject string, at time.Time) ([]agentrules.Memory, error) {
	cleared, _ := m.PersonMemories(context.Background(), []string{subject})
	for _, g := range cleared {
		_, _ = m.DeleteMemory(context.Background(), g.ID, at)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.raiseFloorLocked(floorKey{agentrules.PersonMemory, plugin.Workspace{}, subject}, at)
	return cleared, nil
}

func (m *fakeStore) OptOut(_ context.Context, subject string, at time.Time) ([]agentrules.Memory, error) {
	deleted, _ := m.PersonMemories(context.Background(), []string{subject})
	m.mu.Lock()
	defer m.mu.Unlock()
	m.optedOut[subject] = true
	m.raiseFloorLocked(floorKey{agentrules.PersonMemory, plugin.Workspace{}, subject}, at)
	m.memories = slices.DeleteFunc(m.memories, func(g agentrules.Memory) bool { return g.Scope == agentrules.PersonMemory && g.Subject == subject })
	return deleted, nil
}

func (m *fakeStore) OptIn(_ context.Context, subject string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.optedOut, subject)
	m.raiseFloorLocked(floorKey{agentrules.PersonMemory, plugin.Workspace{}, subject}, at)
	return nil
}

func (m *fakeStore) OptedOut(_ context.Context, subject string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.optedOut[subject], nil
}

func TestOnlyWorkspaceAdminsAddGroupMemories(t *testing.T) {
	m := newFakeStore()
	s := newService(m, &fakeLLM{})

	if _, err := s.AddGroupMemory(t.Context(), group, member, "小明", "群规是不许刷屏"); !errors.As(err, new(*plugin.Denied)) {
		t.Fatalf("AddGroupMemory for a member = %v, want a permission denial", err)
	}
	if all := m.memoriesWhere(func(agentrules.Memory) bool { return true }); len(all) != 0 {
		t.Fatalf("memories after a member's attempt = %+v, want none", all)
	}

	if _, err := s.AddGroupMemory(t.Context(), group, admin, "管理员", "群规是不许刷屏"); err != nil {
		t.Fatal(err)
	}
	if added, _ := m.GroupMemories(t.Context(), group); len(added) != 1 || added[0].Content != "群规是不许刷屏" {
		t.Fatalf("group memories after an admin added one = %+v", added)
	}
}

func TestForgettingAGroupMemoryWithoutBeingAnAdminIsDeniedWhetherOrNotTheMemoryExists(t *testing.T) {
	m := newFakeStore()
	s := newService(m, &fakeLLM{})
	rule := remember(t, m, agentrules.Memory{Scope: agentrules.GroupMemory, Workspace: group, Content: "群规是不许刷屏"})

	for _, id := range []int64{rule, 999} {
		var denied *plugin.Denied
		if err := s.ForgetMemory(t.Context(), group, member, agentrules.GroupMemory, id); !errors.As(err, &denied) || denied.Need != plugin.WorkspaceAdmin {
			t.Errorf("ForgetMemory of group memory #%d by a member = %v, want a denial that needs a workspace admin", id, err)
		}
	}
}

func TestNobodyButTheSubjectForgetsAPersonalMemoryByCommandAndAdminsCannotForgetAnotherGroupsMemory(t *testing.T) {
	m := newFakeStore()
	s := newService(m, &fakeLLM{})
	other := plugin.Workspace{Kind: plugin.Group, ID: "other"}
	personal := agentrules.Memory{Scope: agentrules.PersonMemory, Workspace: group, Subject: member.ID, Content: "我在北京上班"}
	rule := agentrules.Memory{Scope: agentrules.GroupMemory, Workspace: group, Content: "群规是不许刷屏"}

	tests := []struct {
		workspace plugin.Workspace
		actor     plugin.Actor
		memory    agentrules.Memory
	}{
		{group, bystander, personal},
		{group, admin, personal},
		{group, superUser, personal},
		{other, admin, rule},
	}
	for _, tt := range tests {
		id := remember(t, m, tt.memory)
		if err := s.ForgetMemory(t.Context(), tt.workspace, tt.actor, tt.memory.Scope, id); !errors.Is(err, ErrNoMemory) {
			t.Errorf("ForgetMemory of %s memory #%d by %s in %s = %v, want ErrNoMemory", tt.memory.Scope, id, tt.actor.ID, tt.workspace.ID, err)
		}
		if left, _ := m.MemoriesByID(t.Context(), []int64{id}); len(left) != 1 {
			t.Errorf("%s memory #%d was deleted by %s in %s, want it kept", tt.memory.Scope, id, tt.actor.ID, tt.workspace.ID)
		}
	}
}

func TestMyMemoriesHandsOutOnlyTheirNumberInAGroupAndTheMemoriesInPrivate(t *testing.T) {
	m := newFakeStore()
	s := newService(m, &fakeLLM{})
	remember(t, m, agentrules.Memory{Scope: agentrules.PersonMemory, Workspace: group, Subject: member.ID, Content: "最近在看病"})

	inGroup, err := s.MyMemories(t.Context(), group, member)
	if err != nil {
		t.Fatal(err)
	}
	inPrivate, err := s.MyMemories(t.Context(), plugin.PrivateWorkspace(member.ID), member)
	if err != nil {
		t.Fatal(err)
	}

	if inGroup.Count != 1 || len(inGroup.Memories) != 0 || inPrivate.Count != 1 || len(inPrivate.Memories) != 1 {
		t.Fatalf("in the group = %+v, in private = %+v, want one counted in both and listed only in private", inGroup, inPrivate)
	}
}

func TestAPersonalMemoryDigestedInPrivateIsRecalledOnlyInThatPrivateChat(t *testing.T) {
	m := newFakeStore()
	s := newService(m, &fakeLLM{})
	private := plugin.Workspace{Kind: plugin.Private, ID: member.ID}
	remember(t, m, agentrules.Memory{Scope: agentrules.PersonMemory, Workspace: private, Subject: member.ID, Content: "最近在看病", Source: agentrules.FromDigest})
	remember(t, m, agentrules.Memory{Scope: agentrules.PersonMemory, Workspace: private, Subject: member.ID, Content: "希望被叫明哥", Source: agentrules.FromCommand})

	recalled := func(where plugin.Workspace) string {
		t.Helper()
		recalls, _, err := s.Recall(t.Context(), where, nil, []plugin.Actor{member})
		if err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, r := range recalls {
			texts = append(texts, r.Text)
		}
		return strings.Join(texts, "\n")
	}

	if got := recalled(group); strings.Contains(got, "最近在看病") || !strings.Contains(got, "希望被叫明哥") {
		t.Errorf("recalled in a group = %q, want the command's memory without the one digested in private", got)
	}
	if got := recalled(private); !strings.Contains(got, "最近在看病") || !strings.Contains(got, "希望被叫明哥") {
		t.Errorf("recalled in the private chat = %q, want both memories", got)
	}
}
