package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func startWithDigest(t *testing.T, store *Conversation, workspace plugin.Workspace, token string, seq int64, requester string) {
	t.Helper()
	e := agent.Entry{Seq: seq, At: time.Now(), Start: &agent.Start{}}
	if err := store.AppendStart(context.Background(), workspace, token, e, &port.Digest{From: 1, To: seq - 1, RequesterID: requester}); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentClaimsHandOutEachDigestJobOnceAndOneJobPerWorkspaceAtATime(t *testing.T) {
	ctx := context.Background()
	store, _, pool := newAgentStores(t)
	digests := NewMemoryDigests(pool)
	const workspaces = 40
	for i := range workspaces {
		ws := plugin.Workspace{Kind: plugin.Group, ID: fmt.Sprint("g", i)}
		token := lease(t, store, ws)
		startWithDigest(t, store, ws, token, 2, fmt.Sprint("first", i))
		startWithDigest(t, store, ws, token, 3, fmt.Sprint("second", i))
	}

	var mu sync.Mutex
	claimed := map[string]int{}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for misses := 0; misses < 3; {
				job, ok, err := digests.ClaimDigest(ctx, time.Hour)
				switch {
				case err != nil:
					t.Error(err)
					return
				case !ok:
					misses++
				default:
					mu.Lock()
					claimed[job.RequesterID]++
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()

	for i := range workspaces {
		if first, second := claimed[fmt.Sprint("first", i)], claimed[fmt.Sprint("second", i)]; first != 1 || second != 0 {
			t.Errorf("workspace g%d: first job claimed %d times, second %d times, want once and not while the first is leased", i, first, second)
		}
	}
}

func TestADigestJobIsRecordedOnlyWithItsStartEntryAndReadsOnlyItsEntries(t *testing.T) {
	ctx := context.Background()
	store, _, pool := newAgentStores(t)
	digests := NewMemoryDigests(pool)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token := lease(t, store, group)
	now := time.Now()
	msg := func(text string) []agent.Message {
		return []agent.Message{{SpeakerID: "u", Nickname: "小明", Text: text, At: now, Addressed: true, ReplyTo: text}}
	}
	entries := []agent.Entry{
		{Seq: 1, At: now, Start: &agent.Start{}},
		{Seq: 2, At: now, User: msg("早先的话")},
		{Seq: 3, At: now, Reply: &agent.Reply{Protocol: agent.Anthropic, Text: "好", StopReason: agent.StopEnd}},
		{Seq: 4, At: now, User: msg("要整理的话")},
		{Seq: 5, At: now, Reply: &agent.Reply{Protocol: agent.Anthropic, Text: "好", StopReason: agent.StopEnd}},
		{Seq: 6, At: now, User: msg("保留的话")},
	}
	for _, e := range entries {
		if err := store.Append(ctx, group, token, e, nil); err != nil {
			t.Fatal(err)
		}
	}
	taken := agent.Entry{Seq: 6, At: now, Start: &agent.Start{}}
	if err := store.AppendStart(ctx, group, token, taken, &port.Digest{From: 3, To: 5, RequesterID: "u"}); !errors.Is(err, port.ErrConflict) {
		t.Fatalf("AppendStart on a taken seq = %v, want ErrConflict", err)
	}
	if _, ok, err := digests.ClaimDigest(ctx, time.Hour); err != nil || ok {
		t.Fatalf("claim after the failed append = %v, %v, want no job", ok, err)
	}

	start := agent.Entry{Seq: 7, At: now, Start: &agent.Start{FirstKept: 6}}
	if err := store.AppendStart(ctx, group, token, start, &port.Digest{From: 3, To: 5, RequesterID: "u"}); err != nil {
		t.Fatal(err)
	}
	job, ok, err := digests.ClaimDigest(ctx, time.Hour)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if job.Workspace != group || job.Digest != (port.Digest{From: 3, To: 5, RequesterID: "u"}) || job.Attempts != 1 {
		t.Fatalf("job = %+v", job)
	}
	got, err := store.EntriesBetween(ctx, group, job.From, job.To)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Seq != 3 || got[1].User[0].Text != "要整理的话" || got[2].Seq != 5 {
		t.Fatalf("entries = %+v, want seq 3 to 5", got)
	}
}

func TestARetriedDigestJobComesBackWithWhatItAlreadyDigested(t *testing.T) {
	ctx := context.Background()
	store, _, pool := newAgentStores(t)
	digests := NewMemoryDigests(pool)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	startWithDigest(t, store, group, lease(t, store, group), 2, "u")
	job, ok, err := digests.ClaimDigest(ctx, time.Hour)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := digests.MarkDigested(ctx, job.ID, "person:a"); err != nil {
		t.Fatal(err)
	}
	if err := digests.RetryDigest(ctx, job.ID, 0); err != nil {
		t.Fatal(err)
	}

	again, ok, err := digests.ClaimDigest(ctx, time.Hour)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if again.ID != job.ID || again.Attempts != 2 || !slices.Equal(again.Done, []string{"person:a"}) {
		t.Fatalf("retried job = %+v, want the same job on its second attempt with person:a done", again)
	}
	if err := digests.DeleteDigest(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := digests.ClaimDigest(ctx, 0); err != nil || ok {
		t.Fatalf("claim after delete = %v, %v, want no job", ok, err)
	}
}

func TestForgettingRaisesTheDigestFloorOfThePersonEverywhereOrOfTheGroupOnly(t *testing.T) {
	ctx := context.Background()
	_, _, pool := newAgentStores(t)
	memories := NewMemories(pool)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	private := plugin.Workspace{Kind: plugin.Private, ID: "u"}
	saved := map[string]int64{}
	for name, m := range map[string]agent.Memory{
		"here":    {Scope: agent.PersonMemory, Workspace: group, Subject: "u", Content: "在某医院上班"},
		"private": {Scope: agent.PersonMemory, Workspace: private, Subject: "u", Content: "在看心理科"},
		"group":   {Scope: agent.GroupMemory, Workspace: group, Content: "周五开黑"},
	} {
		id, err := save(t, memories, m)
		if err != nil {
			t.Fatal(err)
		}
		saved[name] = id
	}
	at := func(minute int) time.Time { return time.Date(2026, 12, 14, 10, minute, 0, 0, time.UTC) }
	floors := func(ws plugin.Workspace) agent.DigestFloors {
		t.Helper()
		f, err := memories.DigestFloors(ctx, ws, []string{"u", "v"})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	same := func(step string, got, want time.Time) {
		t.Helper()
		if !got.Equal(want) {
			t.Fatalf("%s: floor = %v, want %v", step, got, want)
		}
	}

	if _, err := memories.DeleteMemory(ctx, saved["here"], at(1)); err != nil {
		t.Fatal(err)
	}
	same("personal memory deleted in the group", floors(group).People["u"], at(1))
	if _, err := memories.DeleteMemory(ctx, saved["private"], at(2)); err != nil {
		t.Fatal(err)
	}
	same("personal memory deleted in private, seen from the group", floors(group).People["u"], at(2))
	same("personal memory deleted in private, seen from private", floors(private).People["u"], at(2))
	if _, err := memories.DeleteMemory(ctx, saved["group"], at(3)); err != nil {
		t.Fatal(err)
	}
	same("group memory deleted", floors(group).Group, at(3))
	same("group memory deleted, personal floor", floors(group).People["u"], at(2))
	same("group memory deleted, seen from private", floors(private).Group, time.Time{})
	if _, err := memories.ClearMemories(ctx, "v", at(4)); err != nil {
		t.Fatal(err)
	}
	same("memories cleared, seen from the group", floors(group).People["v"], at(4))
	same("memories cleared, seen from private", floors(private).People["v"], at(4))
	if _, err := memories.OptOut(ctx, "u", at(5)); err != nil {
		t.Fatal(err)
	}
	if f := floors(group); !f.OptedOut["u"] || f.OptedOut["v"] {
		t.Fatalf("after u turned memory off: off = %v", f.OptedOut)
	}
	if err := memories.OptIn(ctx, "u", at(6)); err != nil {
		t.Fatal(err)
	}
	f := floors(group)
	if f.OptedOut["u"] {
		t.Fatal("u is still off after turning memory back on")
	}
	same("memory turned back on, seen from the group", f.People["u"], at(6))
	same("memory turned back on, seen from private", floors(private).People["u"], at(6))
	same("memory turned back on, the other person", f.People["v"], at(4))
}
