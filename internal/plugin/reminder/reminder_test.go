package reminder

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type memoryReminders struct {
	mu   sync.Mutex
	last int64
	rs   map[int64]Reminder
}

func newMemoryReminders() *memoryReminders {
	return &memoryReminders{rs: map[int64]Reminder{}}
}

func (m *memoryReminders) Add(_ context.Context, r Reminder, admit func([]Reminder, int) error) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var byCreator []Reminder
	inWorkspace := 0
	for _, other := range m.rs {
		if other.Status != Active {
			continue
		}
		if other.Creator == r.Creator {
			byCreator = append(byCreator, other)
		}
		if other.Workspace == r.Workspace {
			inWorkspace++
		}
	}
	if err := admit(byCreator, inWorkspace); err != nil {
		return 0, err
	}
	m.last++
	r.ID = m.last
	m.rs[r.ID] = r
	return r.ID, nil
}

func (m *memoryReminders) add(t *testing.T, r Reminder) int64 {
	t.Helper()
	id, err := m.Add(t.Context(), r, func([]Reminder, int) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (m *memoryReminders) Get(_ context.Context, workspace plugin.Workspace, id int64) (Reminder, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rs[id]
	return r, ok && r.Workspace == workspace, nil
}

func (m *memoryReminders) List(_ context.Context, workspace plugin.Workspace, failedSince time.Time) ([]Reminder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rs []Reminder
	for _, r := range m.rs {
		if r.Workspace == workspace && (r.Status == Active || r.Status == Failed && !r.NextAt.Before(failedSince)) {
			rs = append(rs, r)
		}
	}
	slices.SortFunc(rs, func(a, b Reminder) int { return cmp.Or(a.NextAt.Compare(b.NextAt), cmp.Compare(a.ID, b.ID)) })
	return rs, nil
}

func (m *memoryReminders) SetStatus(_ context.Context, id int64, from, to Status, failure string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rs[id]
	if !ok || r.Status != from {
		return false, nil
	}
	r.Status, r.Failure = to, failure
	m.rs[id] = r
	return true, nil
}

func (m *memoryReminders) Claim(_ context.Context, now time.Time, advance func(Reminder) Reminder) (Reminder, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var due *Reminder
	for _, r := range m.rs {
		if r.Status == Active && !r.NextAt.After(now) && (due == nil || r.NextAt.Before(due.NextAt)) {
			due = &r
		}
	}
	if due == nil {
		return Reminder{}, false, nil
	}
	next := advance(*due)
	stored := m.rs[due.ID]
	stored.NextAt, stored.Status, stored.Failure = next.NextAt, next.Status, next.Failure
	m.rs[due.ID] = stored
	return *due, true, nil
}

func (m *memoryReminders) get(id int64) Reminder {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rs[id]
}

type sending struct {
	out    plugin.Outgoing
	stored Reminder
}

type fakeMessenger struct {
	reminders *memoryReminders
	refused   string
	sent      []sending
}

func (f *fakeMessenger) Send(_ context.Context, out plugin.Outgoing) error {
	var stored Reminder
	for id := range f.reminders.last {
		if r := f.reminders.get(id + 1); r.Content == out.Text {
			stored = r
		}
	}
	f.sent = append(f.sent, sending{out: out, stored: stored})
	if out.Text == f.refused {
		return fmt.Errorf("%w：主动消息失败, 无权限", plugin.ErrNotDelivered)
	}
	return nil
}

var group = plugin.Workspace{Kind: plugin.Group, ID: "g"}

func TestADueReminderIsAdvancedBeforeItIsSentAndARefusedOneTimeReminderIsNotRetried(t *testing.T) {
	reminders := newMemoryReminders()
	now := time.Now()
	once := reminders.add(t, Reminder{Workspace: group, Creator: "a", Content: "开会", Repeat: Once, FirstAt: now.Add(-time.Minute), NextAt: now.Add(-time.Minute), Status: Active})
	first := now.Add(-2 * time.Minute)
	daily := reminders.add(t, Reminder{Workspace: group, Creator: "a", Targets: []string{"b"}, Content: "喝水", Repeat: Daily, FirstAt: first, NextAt: first, Status: Active})
	m := &fakeMessenger{reminders: reminders, refused: "开会"}
	deliver := New(reminders, m).Jobs[0].Run

	short, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := deliver(short); err != nil || len(m.sent) != 0 {
		t.Fatalf("a run with less time left than one send = %v after sending %d, want nothing taken", err, len(m.sent))
	}
	for range 2 {
		if err := deliver(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	if len(m.sent) != 2 {
		t.Fatalf("sent %d messages, want each due reminder sent once", len(m.sent))
	}
	for _, s := range m.sent {
		switch s.out.Text {
		case "开会":
			if s.stored.Status != Done {
				t.Fatalf("one-time reminder was %s while it was sent, want it done before sending", s.stored.Status)
			}
		case "喝水":
			if !s.stored.NextAt.Equal(first.AddDate(0, 0, 1)) {
				t.Fatalf("daily reminder was next at %s while it was sent, want tomorrow before sending", s.stored.NextAt)
			}
			if s.out.OnBehalfOf != "a" || !slices.Equal(s.out.Mentions, []string{"b"}) || len(s.out.Buttons) != 1 || s.out.Buttons[0].Label != "不再提醒" || !slices.Equal(s.out.Buttons[0].Users, []string{"a", "b"}) {
				t.Fatalf("daily reminder went out as %+v, want it sent for a, mentioning b and carrying 不再提醒 for a and b", s.out)
			}
		}
	}
	if r := reminders.get(once); r.Status != Failed || !strings.Contains(r.Failure, "无权限") {
		t.Fatalf("refused one-time reminder is %s with reason %q, want it failed with the platform's reason", r.Status, r.Failure)
	}
	if r := reminders.get(daily); r.Status != Active || r.Failure != "" {
		t.Fatalf("delivered daily reminder is %s with reason %q, want it still active without a failure", r.Status, r.Failure)
	}
}

func runTool(t *testing.T, p plugin.Plugin, name string, call plugin.ToolCall, args map[string]any) plugin.ToolReply {
	t.Helper()
	i := slices.IndexFunc(p.Tools, func(tool plugin.Tool) bool { return tool.Name == name })
	data, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	call.Args = data
	reply, err := p.Tools[i].Run(t.Context(), call)
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestAMentionThatIsNotInTheUsersMessageIsRejected(t *testing.T) {
	reminders := newMemoryReminders()
	p := New(reminders, &fakeMessenger{reminders: reminders})
	a := plugin.Actor{ID: "a", Role: plugin.RoleMember}
	call := plugin.ToolCall{Workspace: group, Actor: a, Speakers: []plugin.Actor{a}, Mentioned: []string{"B"}}
	at := time.Now().Add(10 * time.Minute).In(timezone.Beijing).Format(time.RFC3339)

	for _, mention := range []string{"<@C>", "<@B> <@C>", "<@all>", "B"} {
		if reply := runTool(t, p, "set_reminder", call, map[string]any{"at": at, "content": "出来吃饭", "mention": mention}); !reply.Error {
			t.Fatalf("mention %q was accepted with %q, want it rejected", mention, reply.Text)
		}
	}
	if reminders.last != 0 {
		t.Fatalf("%d reminders stored after rejected mentions, want none", reminders.last)
	}
	if reply := runTool(t, p, "set_reminder", call, map[string]any{"at": at, "content": "出来吃饭", "mention": "<@B>"}); reply.Error {
		t.Fatalf("mention of B from the user's message was rejected with %q", reply.Text)
	}
	if r := reminders.get(1); !slices.Equal(r.Targets, []string{"B"}) || r.Creator != "a" {
		t.Fatalf("stored reminder = %+v, want a reminding B", r)
	}
}

func TestTheSameReminderIsNotSetTwice(t *testing.T) {
	reminders := newMemoryReminders()
	p := New(reminders, &fakeMessenger{reminders: reminders})
	a := plugin.Actor{ID: "a", Role: plugin.RoleMember}
	call := plugin.ToolCall{Workspace: group, Actor: a, Speakers: []plugin.Actor{a}, Mentioned: []string{"B"}}
	at := time.Now().Add(10 * time.Minute).In(timezone.Beijing).Format(time.RFC3339)
	args := map[string]any{"at": at, "content": "出来吃饭"}
	runTool(t, p, "set_reminder", call, args)

	reply := runTool(t, p, "set_reminder", call, args)

	if reminders.last != 1 || reply.Error || len(reply.Buttons) != 1 || reply.Buttons[0].Data != "1" {
		t.Fatalf("setting it again = %+v with %d reminders stored, want the button of the one already set", reply, reminders.last)
	}
	elsewhere := call
	elsewhere.Workspace.ID = "h"
	runTool(t, p, "set_reminder", elsewhere, args)
	args["repeat"] = string(Daily)
	runTool(t, p, "set_reminder", call, args)
	args["mention"] = "<@B>"
	runTool(t, p, "set_reminder", call, args)
	if reminders.last != 4 {
		t.Fatalf("%d reminders stored, want another one for each of the other group, the repetition and the mention", reminders.last)
	}
}

func TestAReminderOverTheLimitOfItsCreatorOrItsWorkspaceIsNotStored(t *testing.T) {
	tests := []struct {
		name     string
		existing int
		reminder func(i int) Reminder
		want     bool
	}{
		{"creator below the limit", 19, func(i int) Reminder { return Reminder{Workspace: plugin.PrivateWorkspace("a"), Creator: "a"} }, true},
		{"creator at the limit in other workspaces", 20, func(i int) Reminder { return Reminder{Workspace: plugin.PrivateWorkspace("a"), Creator: "a"} }, false},
		{"workspace below the limit", 99, func(i int) Reminder { return Reminder{Workspace: group, Creator: idData(int64(i))} }, true},
		{"workspace at the limit", 100, func(i int) Reminder { return Reminder{Workspace: group, Creator: idData(int64(i))} }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reminders := newMemoryReminders()
			for i := range tt.existing {
				r := tt.reminder(i)
				r.Status = Active
				reminders.add(t, r)
			}
			a := plugin.Actor{ID: "a", Role: plugin.RoleMember}
			at := time.Now().Add(10 * time.Minute).In(timezone.Beijing).Format(time.RFC3339)

			reply := runTool(t, New(reminders, &fakeMessenger{reminders: reminders}), "set_reminder",
				plugin.ToolCall{Workspace: group, Actor: a, Speakers: []plugin.Actor{a}}, map[string]any{"at": at, "content": "喝水"})

			if stored := int(reminders.last) > tt.existing; stored != tt.want || reply.Error == tt.want {
				t.Fatalf("stored = %t with %q, want stored = %t", stored, reply.Text, tt.want)
			}
		})
	}
}

func command(t *testing.T, p plugin.Plugin, name string, call plugin.Call) string {
	t.Helper()
	i := slices.IndexFunc(p.Commands, func(c plugin.Command) bool { return slices.Contains(c.Names, name) })
	reply, err := p.Commands[i].Run(t.Context(), call)
	if err != nil {
		t.Fatal(err)
	}
	return reply.Text
}

func TestOnlyTheCreatorTheTargetsAndWorkspaceAdminsSeeAndDeleteAReminder(t *testing.T) {
	reminders := newMemoryReminders()
	p := New(reminders, &fakeMessenger{reminders: reminders})
	at := time.Now().Add(time.Hour)
	id := reminders.add(t, Reminder{Workspace: group, Creator: "a", Targets: []string{"b"}, Content: "交周报", Repeat: Once, FirstAt: at, NextAt: at, Status: Active})
	member := plugin.Actor{ID: "c", Role: plugin.RoleMember}
	target := plugin.Actor{ID: "b", Role: plugin.RoleMember}
	admin := plugin.Actor{ID: "d", Role: plugin.RoleAdmin}

	for _, tt := range []struct {
		actor plugin.Actor
		sees  bool
	}{{member, false}, {target, true}, {admin, true}} {
		if got := command(t, p, "提醒列表", plugin.Call{Workspace: group, Actor: tt.actor}); strings.Contains(got, "交周报") != tt.sees {
			t.Fatalf("list for %s = %q, want the reminder listed: %v", tt.actor.ID, got, tt.sees)
		}
	}
	command(t, p, "删除提醒", plugin.Call{Workspace: group, Actor: member, Args: "1"})
	if got := reminders.get(id).Status; got != Active {
		t.Fatalf("reminder after a member who neither set it nor is reminded deleted it = %s, want it still active", got)
	}
	command(t, p, "删除提醒", plugin.Call{Workspace: group, Actor: admin, Args: "1"})
	if got := reminders.get(id).Status; got != Canceled {
		t.Fatalf("reminder after a group admin deleted it = %s, want it canceled", got)
	}
	if _, err := p.Press(t.Context(), plugin.Press{Workspace: group, Actor: target, Data: idData(id)}); !errors.Is(err, plugin.ErrAlreadyDone) {
		t.Fatalf("pressing 取消提醒 of a deleted reminder = %v, want ErrAlreadyDone so nothing is sent again", err)
	}
}

func TestAReminderBelongsToTheSpeakerWhoAskedEvenWhenSomeoneElseSpokeLast(t *testing.T) {
	reminders := newMemoryReminders()
	p := New(reminders, &fakeMessenger{reminders: reminders})
	asker := plugin.Actor{ID: "AAAAAAAA0001", Role: plugin.RoleMember}
	last := plugin.Actor{ID: "BBBBBBBB0002", Role: plugin.RoleMember}
	call := plugin.ToolCall{Workspace: group, Actor: last, Speakers: []plugin.Actor{asker, last}}
	at := time.Now().Add(10 * time.Minute).In(timezone.Beijing).Format(time.RFC3339)

	if reply := runTool(t, p, "set_reminder", call, map[string]any{"at": at, "content": "交周报"}); !reply.Error {
		t.Fatalf("a reminder without requester in a batch of two speakers was set with %q, want it refused", reply.Text)
	}
	reply := runTool(t, p, "set_reminder", call, map[string]any{"at": at, "content": "交周报", "requester": "AAAAAAAA"})
	if reply.Error || len(reply.Buttons) != 1 || !slices.Equal(reply.Buttons[0].Users, []string{asker.ID}) {
		t.Fatalf("set_reminder for the asker = %+v, want it set with a cancel button only the asker can press", reply)
	}
	if r := reminders.get(1); r.Creator != asker.ID || !slices.Equal(r.targets(), []string{asker.ID}) {
		t.Fatalf("stored reminder = %+v, want it set by and reminding the asker", r)
	}
	if reply := runTool(t, p, "cancel_reminder", call, map[string]any{"id": 1, "requester": "BBBBBBBB"}); !reply.Error {
		t.Fatalf("the last speaker canceling the asker's reminder got %q, want a refusal", reply.Text)
	}
	if got := reminders.get(1).Status; got != Active {
		t.Fatalf("reminder after the last speaker tried to cancel it = %s, want it still active", got)
	}
}

func TestTheAgentUsesAdminPowersOverRemindersOnlyWithWorkspaceAdminAuthority(t *testing.T) {
	reminders := newMemoryReminders()
	p := New(reminders, &fakeMessenger{reminders: reminders})
	at := time.Now().Add(time.Hour)
	id := reminders.add(t, Reminder{Workspace: group, Creator: "CCCCCCCC0003", Content: "交周报", Repeat: Once, FirstAt: at, NextAt: at, Status: Active})
	admin := plugin.Actor{ID: "AAAAAAAA0001", Role: plugin.RoleAdmin}
	withoutAuthority := plugin.ToolCall{Workspace: group, Actor: admin, Speakers: []plugin.Actor{admin}, Authority: plugin.Everyone}

	if reply := runTool(t, p, "list_reminders", withoutAuthority, map[string]any{}); reply.Error || strings.Contains(reply.Text, "交周报") {
		t.Fatalf("list_reminders for an admin without admin authority = %+v, want someone else's reminder hidden", reply)
	}
	if reply := runTool(t, p, "cancel_reminder", withoutAuthority, map[string]any{"id": id}); !reply.Error || reminders.get(id).Status != Active {
		t.Fatalf("cancel_reminder for an admin without admin authority = %q, reminder %s, want a refusal and the reminder still active", reply.Text, reminders.get(id).Status)
	}
	withAuthority := withoutAuthority
	withAuthority.Authority = plugin.WorkspaceAdmin
	if reply := runTool(t, p, "cancel_reminder", withAuthority, map[string]any{"id": id}); reply.Error || reminders.get(id).Status != Canceled {
		t.Fatalf("cancel_reminder with admin authority = %q, reminder %s, want it canceled", reply.Text, reminders.get(id).Status)
	}
}
