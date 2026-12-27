package postgres

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func lease(t *testing.T, store *Conversation, workspace plugin.Workspace) string {
	t.Helper()
	token, ok, err := store.Acquire(context.Background(), workspace, time.Hour)
	if err != nil || !ok {
		t.Fatalf("Acquire = %v, %v", ok, err)
	}
	return token
}

func openTurn(t *testing.T, store *Conversation, workspace plugin.Workspace, token string, seq int64) {
	t.Helper()
	if err := store.CommitTurn(context.Background(), workspace, token, agent.Entry{Seq: seq, At: time.Now(), User: []agent.Message{{SpeakerID: "u", Text: "问题"}}}, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestLeaseIsExclusiveAndOnlyItsHolderCanRenewOrReleaseIt(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token, ok, err := s.Acquire(ctx, group, time.Minute)
	if err != nil || !ok {
		t.Fatalf("Acquire = %v, %v", ok, err)
	}
	if _, ok, _ := s.Acquire(ctx, group, time.Minute); ok {
		t.Fatal("a held lease was acquired twice")
	}
	if ok, err := s.Renew(ctx, group, "other", time.Minute); err != nil || ok {
		t.Fatalf("Renew by a stranger = %v, %v", ok, err)
	}
	if err := s.Release(ctx, group, "other"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Acquire(ctx, group, time.Minute); ok {
		t.Fatal("a stranger released the lease")
	}
	if ok, err := s.Renew(ctx, group, token, time.Minute); err != nil || !ok {
		t.Fatalf("Renew by the holder = %v, %v", ok, err)
	}
	if err := s.Release(ctx, group, token); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Acquire(ctx, group, time.Minute); !ok {
		t.Fatal("the lease is still held after the holder released it")
	}
}

func TestAStopRequestReachesOnlyTheTurnItNamesAndIsReportedWhenThatTurnEnds(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token, ok, err := s.Acquire(ctx, group, time.Minute)
	if err != nil || !ok {
		t.Fatalf("Acquire = %v, %v", ok, err)
	}
	openTurn(t, s, group, token, 2)
	first := port.RunningTurn{Token: token, Seq: 2, Speakers: []string{"a", "b"}}
	if ok, err := s.StartAnswering(ctx, group, first); err != nil || !ok {
		t.Fatalf("StartAnswering = %v, %v", ok, err)
	}
	if got, running, err := s.RunningTurn(ctx, group); err != nil || !running || !reflect.DeepEqual(got, first) {
		t.Fatalf("RunningTurn = %+v, %v, %v, want %+v", got, running, err, first)
	}
	for _, stop := range []agent.StopKind{agent.ResetStop, agent.PlainStop} {
		if ok, err := s.RequestStop(ctx, group, first, stop); err != nil || !ok {
			t.Fatalf("RequestStop = %v, %v", ok, err)
		}
	}
	if stop, err := s.StopRequested(ctx, group, first); err != nil || !stop {
		t.Fatalf("StopRequested = %v, %v", stop, err)
	}
	if stop, err := s.StopAnswering(ctx, group, first); err != nil || stop != agent.ResetStop {
		t.Fatalf("StopAnswering = %v, %v, want the reset requested first, not the plain stop after it", stop, err)
	}
	if ok, _ := s.RequestStop(ctx, group, first, agent.PlainStop); ok {
		t.Fatal("a stop request reached a turn that had ended")
	}

	openTurn(t, s, group, token, 5)
	second := port.RunningTurn{Token: token, Seq: 5, Speakers: []string{"a"}}
	if ok, err := s.StartAnswering(ctx, group, second); err != nil || !ok {
		t.Fatalf("StartAnswering = %v, %v", ok, err)
	}
	if ok, _ := s.RequestStop(ctx, group, first, agent.PlainStop); ok {
		t.Fatal("a late stop request for the first turn reached the next turn of the same lease")
	}
	if stop, err := s.StopAnswering(ctx, group, second); err != nil || stop != agent.NotStopped {
		t.Fatalf("StopAnswering of the next turn = %v, %v, want it not stopped", stop, err)
	}
}

func TestATurnLivesOnlyAsLongAsItsLease(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token := lease(t, s, group)
	openTurn(t, s, group, token, 1)
	if ok, err := s.StartAnswering(ctx, group, port.RunningTurn{Token: "stranger", Seq: 1}); err != nil || ok {
		t.Fatalf("StartAnswering without the lease = %v, %v", ok, err)
	}
	if ok, err := s.StartAnswering(ctx, group, port.RunningTurn{Token: token, Seq: 1}); err != nil || !ok {
		t.Fatalf("StartAnswering = %v, %v", ok, err)
	}
	if _, err := s.Renew(ctx, group, token, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	if _, running, err := s.RunningTurn(ctx, group); err != nil || running {
		t.Fatalf("RunningTurn after the lease expired = %v, %v", running, err)
	}

	token, _, err := s.Acquire(ctx, group, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, running, err := s.RunningTurn(ctx, group); err != nil || running {
		t.Fatalf("RunningTurn after another instance took the lease over = %v, %v", running, err)
	}
	if _, err := s.StartAnswering(ctx, group, port.RunningTurn{Token: token, Seq: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(ctx, group, token); err != nil {
		t.Fatal(err)
	}
	if _, running, err := s.RunningTurn(ctx, group); err != nil || running {
		t.Fatalf("RunningTurn after the lease was released = %v, %v", running, err)
	}
}

func TestAHolderWhoseLeaseWasTakenOverCanNoLongerWriteTheLogOrTheTurn(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	now := time.Now()
	for _, replyTo := range []string{"m1", "m2"} {
		if err := store.Enqueue(ctx, group, agent.Message{SpeakerID: "u", Text: replyTo, At: now, Addressed: true, ReplyTo: replyTo}); err != nil {
			t.Fatal(err)
		}
	}
	queued, err := store.Queue(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	old := lease(t, store, group)
	if err := store.Append(ctx, group, old, agent.Entry{Seq: 1, At: now, Start: &agent.Start{}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.CommitTurn(ctx, group, old, agent.Entry{Seq: 2, At: now, User: []agent.Message{queued[0].Message}}, []int64{queued[0].ID}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Renew(ctx, group, old, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	lease(t, store, group)

	reply := &agent.Reply{Protocol: agent.Anthropic, Text: "好", StopReason: agent.StopEnd}
	for name, err := range map[string]error{
		"Append":      store.Append(ctx, group, old, agent.Entry{Seq: 3, At: now, Reply: reply}, nil),
		"AppendStart": store.AppendStart(ctx, group, old, agent.Entry{Seq: 3, At: now, Start: &agent.Start{}}, nil),
		"CommitTurn":  store.CommitTurn(ctx, group, old, agent.Entry{Seq: 3, At: now, User: []agent.Message{queued[1].Message}}, []int64{queued[1].ID}, nil),
		"ResumeTurn":  store.ResumeTurn(ctx, group, old, 2),
		"SetTurnTask": store.SetTurnTask(ctx, group, old, 2, 7),
		"FinishTurn":  store.FinishTurn(ctx, group, old, 2),
	} {
		if !errors.Is(err, port.ErrConflict) {
			t.Errorf("%s by the old holder = %v, want ErrConflict", name, err)
		}
	}
	if entries, err := store.Segment(ctx, group); err != nil || len(entries) != 2 {
		t.Fatalf("Segment = %d entries, %v, want only the two written before the takeover", len(entries), err)
	}
	if got, err := store.UnfinishedTurn(ctx, group); err != nil || got != (port.UnfinishedTurn{Seq: 2}) {
		t.Fatalf("UnfinishedTurn = %+v, %v, want the turn left to the new holder as it was", got, err)
	}
	if left, err := store.Queue(ctx, group); err != nil || len(left) != 1 {
		t.Fatalf("Queue = %+v, %v, want the input the old holder tried to take still there", left, err)
	}
}

func TestAWriteThatWaitedBehindATakeoverIsRefused(t *testing.T) {
	ctx := context.Background()
	store, _, pool := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token := lease(t, store, group)
	if err := store.Append(ctx, group, token, agent.Entry{Seq: 1, At: time.Now(), Start: &agent.Start{}}, nil); err != nil {
		t.Fatal(err)
	}
	takeover, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = takeover.Rollback(ctx) }()
	if _, err := takeover.Exec(ctx, "UPDATE platform.agent_runs SET owner = 'taker' WHERE workspace_kind = 'group' AND workspace_id = 'g'"); err != nil {
		t.Fatal(err)
	}

	written := make(chan error, 1)
	go func() {
		written <- store.Append(ctx, group, token, agent.Entry{Seq: 2, At: time.Now(), User: []agent.Message{{SpeakerID: "u", Text: "问题"}}}, nil)
	}()
	pgtest.WaitForLockWaiters(t, pool, func(waiting int) bool { return waiting > 0 || len(written) > 0 })
	if err := takeover.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	if err := <-written; !errors.Is(err, port.ErrConflict) {
		t.Fatalf("Append that waited behind the takeover = %v, want ErrConflict", err)
	}
	if entries, err := store.Segment(ctx, group); err != nil || len(entries) != 1 {
		t.Fatalf("Segment = %d entries, %v, want the refused entry left out", len(entries), err)
	}
}

func TestATakeoverWaitsForAWriteThatAlreadyConfirmedItsLease(t *testing.T) {
	ctx := context.Background()
	store, _, pool := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	old, ok, err := store.Acquire(ctx, group, time.Nanosecond)
	if err != nil || !ok {
		t.Fatalf("Acquire = %v, %v", ok, err)
	}
	if err := store.Append(ctx, group, old, agent.Entry{Seq: 1, At: time.Now(), Start: &agent.Start{}}, nil); err != nil {
		t.Fatal(err)
	}
	entry := agent.Entry{Seq: 2, At: time.Now(), User: []agent.Message{{SpeakerID: "u", Text: "问题"}}}
	params, err := entryParams(group, entry)
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(ctx) }()
	if err := query.New(blocker).InsertEntry(ctx, params); err != nil {
		t.Fatal(err)
	}
	written := make(chan error, 1)
	go func() { written <- store.Append(ctx, group, old, entry, nil) }()
	pgtest.WaitForLockWaiters(t, pool, func(waiting int) bool { return waiting > 0 || len(written) > 0 })

	type takeover struct {
		ok  bool
		err error
		log []agent.Entry
	}
	took := make(chan takeover, 1)
	go func() {
		_, ok, err := store.Acquire(ctx, group, time.Minute)
		log, _ := store.Segment(ctx, group)
		took <- takeover{ok, err, log}
	}()
	pgtest.WaitForLockWaiters(t, pool, func(waiting int) bool { return waiting > 1 || len(took) > 0 })
	if err := blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	if err := <-written; err != nil {
		t.Fatalf("Append by the old holder = %v", err)
	}
	got := <-took
	if got.err != nil || !got.ok || len(got.log) != 2 {
		t.Fatalf("takeover = %v, %v, then read %d entries, want it to succeed only after the old holder's entry was written", got.ok, got.err, len(got.log))
	}
}
