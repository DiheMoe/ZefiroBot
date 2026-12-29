package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func newTasks(t *testing.T) *Tasks {
	t.Helper()
	pool := newPlatformDatabase(t)
	return NewTasks(pool)
}

var taskNow = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func addTask(t *testing.T, s *Tasks, status task.Status, target string) task.Task {
	t.Helper()
	added, err := s.AddTask(context.Background(), task.Task{
		Target:      target,
		BasedOn:     3,
		Text:        "加一个命令",
		Workspace:   plugin.Workspace{Kind: plugin.Group, ID: "g"},
		RequesterID: "u",
		Status:      status,
		CreatedAt:   taskNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	return added
}

func claim(t *testing.T, s *Tasks, leaseID string, expires time.Time, repos ...string) (task.Task, bool) {
	t.Helper()
	lease := task.Lease{ID: leaseID, RunnerID: "runner", ExpiresAt: expires}
	claimed, ok, err := s.ClaimTask(context.Background(), lease, claimFor(repos...))
	if err != nil {
		t.Fatal(err)
	}
	return claimed, ok
}

func claimFor(repos ...string) func(task.Task) (task.Task, bool) {
	return func(t task.Task) (task.Task, bool) { return t.Claim(repos, taskNow) }
}

func failLapsed(t *testing.T, s *Tasks, now time.Time) []task.Task {
	t.Helper()
	ended, err := s.FailLapsedTasks(context.Background(), func(t task.Task, leaseExpires time.Time) (task.Task, bool) {
		return t.FailIfLeaseExpired(leaseExpires, now)
	})
	if err != nil {
		t.Fatal(err)
	}
	return ended
}

func expirePending(t *testing.T, s *Tasks, now time.Time) {
	t.Helper()
	if err := s.ExpirePendingTasks(context.Background(), func(t task.Task) (task.Task, bool) { return t.Expire(now) }); err != nil {
		t.Fatal(err)
	}
}

func storedLease(s *Tasks, id int64) (task.Lease, error) {
	var leaseID, runnerID *string
	var expires *time.Time
	err := s.pool.QueryRow(context.Background(), "SELECT lease_id, runner_id, lease_expires_at FROM platform.tasks WHERE id = $1", id).Scan(&leaseID, &runnerID, &expires)
	return task.Lease{ID: deref(leaseID), RunnerID: deref(runnerID), ExpiresAt: deref(expires)}, err
}

func TestTwoRunnersClaimingAtOnceNeverGetTheSameTask(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	const tasks = 20
	var want []int64
	for range tasks {
		want = append(want, addTask(t, s, task.Queued, "zefiro").ID)
	}
	elsewhere := addTask(t, s, task.Queued, "other")
	pending := addTask(t, s, task.Pending, "zefiro")

	var mu sync.Mutex
	var got []int64
	var claiming sync.WaitGroup
	for runner := range 8 {
		claiming.Go(func() {
			for n := 0; ; n++ {
				lease := task.Lease{ID: fmt.Sprintf("lease-%d-%d", runner, n), RunnerID: fmt.Sprint("runner-", runner), ExpiresAt: taskNow.Add(task.LeaseTTL)}
				claimed, ok, err := s.ClaimTask(ctx, lease, claimFor("zefiro"))
				if err != nil {
					t.Error(err)
					return
				}
				if !ok {
					return
				}
				if got, err := storedLease(s, claimed.ID); err != nil || claimed.Status != task.Running || got.ID != lease.ID || got.RunnerID != lease.RunnerID || !got.ExpiresAt.Equal(lease.ExpiresAt) || !claimed.StartedAt.Equal(taskNow) {
					t.Errorf("claimed task = %+v, want it running under lease %+v", claimed, lease)
				}
				mu.Lock()
				got = append(got, claimed.ID)
				mu.Unlock()
			}
		})
	}
	claiming.Wait()

	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("claimed tasks = %v, want each of %v exactly once", got, want)
	}
	for _, id := range []int64{elsewhere.ID, pending.ID} {
		if left, err := s.Task(ctx, id); err != nil || left.Status == task.Running {
			t.Fatalf("task %d = %s, %v, want it left alone: its repository is not on this runner or it was never confirmed", id, left.Status, err)
		}
	}
}

func TestAClaimRepeatedWithTheSameLeaseGetsTheSameTaskAndNeverASecondOne(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	first, second := addTask(t, s, task.Queued, ""), addTask(t, s, task.Queued, "")
	expires := taskNow.Add(task.LeaseTTL)

	claimed, ok := claim(t, s, "lease-lost-in-transit", expires)
	if !ok || claimed.ID != first.ID {
		t.Fatalf("first claim = %+v, %v, want task %d", claimed, ok, first.ID)
	}
	again, ok := claim(t, s, "lease-lost-in-transit", expires.Add(time.Minute))
	if stored, err := storedLease(s, first.ID); err != nil || !ok || again.ID != first.ID || !stored.ExpiresAt.Equal(expires.Add(time.Minute)) {
		t.Fatalf("repeated claim = %+v, %v, want task %d again with the lease extended", again, ok, first.ID)
	}
	if stored, err := s.Task(ctx, second.ID); err != nil || stored.Status != task.Queued {
		t.Fatalf("second task = %s, %v, want it still queued", stored.Status, err)
	}
	other := task.Lease{ID: "lease-lost-in-transit", RunnerID: "another-runner", ExpiresAt: expires}
	if got, ok, err := s.ClaimTask(ctx, other, claimFor()); err != nil || ok {
		t.Fatalf("claim by another runner with the same lease = %+v, %v, %v, want nothing", got, ok, err)
	}

	failLapsed(t, s, expires.Add(time.Hour))
	if got, ok := claim(t, s, "lease-lost-in-transit", expires); ok {
		t.Fatalf("claim with the lease of a finished task = %+v, want nothing", got)
	}
	if stored, err := s.Task(ctx, second.ID); err != nil || stored.Status != task.Queued {
		t.Fatalf("second task = %s, %v, want it still queued", stored.Status, err)
	}
	if next, ok := claim(t, s, "a-fresh-lease-id", expires); !ok || next.ID != second.ID {
		t.Fatalf("claim with a fresh lease = %+v, %v, want task %d", next, ok, second.ID)
	}
}

func TestSweepsEndLapsedAndUnconfirmedTasksWhileALiveOneRunsOnAndHearsItsCancelRequest(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	if err := s.SeeRunner(ctx, task.Runner{ID: "runner", Version: "1", Repos: []string{"zefiro"}, SeenAt: taskNow}); err != nil {
		t.Fatal(err)
	}
	addTask(t, s, task.Queued, "")
	addTask(t, s, task.Queued, "")
	queued := addTask(t, s, task.Queued, "")
	old := addTask(t, s, task.Pending, "")
	lapsed, _ := claim(t, s, "lapsed", taskNow.Add(task.LeaseTTL))
	alive, _ := claim(t, s, "alive", taskNow.Add(task.LeaseTTL))
	canceling, err := alive.Cancel(taskNow)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SaveTask(ctx, canceling); err != nil || !ok {
		t.Fatalf("SaveTask of the cancel request = %v, %v", ok, err)
	}
	later := taskNow.Add(task.LeaseTTL + time.Second)
	if renewed, ok, err := s.RenewLease(ctx, "alive", later.Add(task.LeaseTTL), later); err != nil || !ok || renewed.ID != alive.ID || !renewed.CancelRequested {
		t.Fatalf("RenewLease of a running task = %+v, %v, %v, want task %d with its cancel request so that the runner stops it", renewed, ok, err, alive.ID)
	}

	if ended := failLapsed(t, s, later); len(ended) != 1 || ended[0].ID != lapsed.ID {
		t.Fatalf("tasks ended by the sweep = %+v, want task %d so that the user is told", ended, lapsed.ID)
	}
	if failed, err := s.Task(ctx, lapsed.ID); err != nil || failed.Status != task.Failed || !strings.HasPrefix(failed.Result.FailureText(), "Runner 失联") || !failed.FinishedAt.Equal(later) {
		t.Fatalf("task whose lease lapsed = %+v, %v, want it failed", failed, err)
	}
	if again := failLapsed(t, s, later); len(again) != 0 {
		t.Fatalf("tasks ended by a second sweep = %+v, want none so that nobody is notified twice", again)
	}
	if _, ok, err := s.RenewLease(ctx, "lapsed", later.Add(task.LeaseTTL), later); err != nil || ok {
		t.Fatalf("RenewLease of the failed task = %v, %v, want false", ok, err)
	}
	for id, want := range map[int64]task.Status{alive.ID: task.Running, queued.ID: task.Queued, old.ID: task.Pending} {
		if got, err := s.Task(ctx, id); err != nil || got.Status != want {
			t.Fatalf("task %d = %s, %v, want %s", id, got.Status, err, want)
		}
	}
	runners, err := s.Runners(ctx)
	if err != nil || len(runners) != 1 || !runners[0].SeenAt.Equal(later) {
		t.Fatalf("runners = %+v, %v, want the renewal to count as the runner being seen", runners, err)
	}

	expirePending(t, s, later)
	if got, err := s.Task(ctx, old.ID); err != nil || got.Status != task.Expired {
		t.Fatalf("unconfirmed task = %s, %v, want expired", got.Status, err)
	}
	if got, err := s.Task(ctx, queued.ID); err != nil || got.Status != task.Queued {
		t.Fatalf("queued task = %s, %v, want it untouched by the expiry of pending tasks", got.Status, err)
	}
}

func TestATaskWhoseLeaseIsRenewedWhileItIsBeingFailedKeepsRunning(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	addTask(t, s, task.Queued, "")
	owner, _ := claim(t, s, "renewed-just-in-time", taskNow.Add(task.LeaseTTL))
	relayed, err := s.AddTaskMessage(ctx, task.Message{TaskID: owner.ID, Text: "先别动迁移", Workspace: owner.Workspace, ReplyTo: "m1", CreatedAt: taskNow}, task.Task.CheckActive)
	if err != nil {
		t.Fatal(err)
	}
	later := taskNow.Add(task.LeaseTTL + time.Second)
	lapsed := false

	ended, err := s.FailLapsedTasks(ctx, func(current task.Task, leaseExpires time.Time) (task.Task, bool) {
		if _, ok, err := s.RenewLease(ctx, "renewed-just-in-time", later.Add(task.LeaseTTL), later); err != nil || !ok {
			t.Fatalf("RenewLease = %v, %v", ok, err)
		}
		current, lapsed = current.FailIfLeaseExpired(leaseExpires, later)
		return current, lapsed
	})

	if err != nil || !lapsed || len(ended) != 0 {
		t.Fatalf("FailLapsedTasks = %+v, %v with the lease it read lapsed: %v, want a lapsed lease, no task ended and no error", ended, err, lapsed)
	}
	if got, err := s.Task(ctx, owner.ID); err != nil || got.Status != task.Running {
		t.Fatalf("task = %s, %v, want it still running, or its runner is told to stop a sandbox that was working", got.Status, err)
	}
	if left, err := s.UnansweredTaskMessages(ctx, owner.ID); err != nil || len(left) != 1 || left[0].ID != relayed.ID {
		t.Fatalf("unanswered messages = %+v, %v, want the relay still waiting for the coding agent", left, err)
	}
}

func TestSaveTaskRefusesToOverwriteAChangeItHasNotSeen(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	pending := addTask(t, s, task.Pending, "zefiro")
	if err := s.MarkCardShown(ctx, pending.ID, taskNow); err != nil {
		t.Fatal(err)
	}
	shown, err := s.Task(ctx, pending.ID)
	if err != nil {
		t.Fatal(err)
	}
	queued, err := shown.Confirm(taskNow)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SaveTask(ctx, queued); err != nil || !ok {
		t.Fatalf("SaveTask = %v, %v", ok, err)
	}
	running, _ := claim(t, s, "lease", taskNow.Add(task.LeaseTTL), "zefiro")
	stale := running

	canceling, err := running.Cancel(taskNow)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SaveTask(ctx, canceling); err != nil || !ok {
		t.Fatalf("SaveTask = %v, %v", ok, err)
	}
	reporting, err := stale.Record([]task.Event{{Kind: task.Said, Text: "在跑测试"}}, taskNow)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SaveTask(ctx, reporting); err != nil || ok {
		t.Fatalf("SaveTask of a stale task = %v, %v, want false or the cancel request is lost", ok, err)
	}

	current, err := s.Task(ctx, running.ID)
	if err != nil || !current.CancelRequested {
		t.Fatalf("task = %+v, %v, want the cancel request kept", current, err)
	}
	recorded, err := current.Record([]task.Event{
		{Kind: task.ToolCalled, Call: task.ToolCall{Tool: "Bash", Detail: "go test ./..."}},
		{Kind: task.TodosChanged, Todos: []task.Todo{{Text: "写测试", State: task.TodoInProgress}}},
		{Kind: task.Said, Text: "在跑测试"},
		{Kind: task.UsageChanged, Cost: 420000, Turns: 9},
	}, taskNow)
	if err != nil {
		t.Fatal(err)
	}
	if recorded, err = recorded.Published("site", "https://site.example"); err != nil {
		t.Fatal(err)
	}
	if recorded, err = recorded.Delivered(task.File{Name: "安装包.zip", URL: "https://files.example/downloads/1/a.zip"}); err != nil {
		t.Fatal(err)
	}
	finished, err := recorded.Finish(task.Failed, task.Result{
		Failures: []task.Failure{
			{Kind: task.FailureOutOfQuota, ResetsAt: time.Unix(math.MaxInt64, 0)},
			{Kind: task.FailureMayBeIncomplete, Detail: "一句话", MemoryLimit: 8 << 30, Limit: 20 * time.Minute, ExitCode: 137, Path: "tasks/7/out"},
		},
		Branch:    task.Branch(running.ID),
		Commits:   []string{"feat: 加一个命令"},
		DiffStat:  task.DiffStat{Files: 2, Added: 9, Deleted: 3},
		PatchPath: "tasks/7/uncommitted.patch",
		Report:    "做完了",
		Cost:      1230000,
		Turns:     35,
		Duration:  42 * time.Minute,
	}, taskNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SaveTask(ctx, finished); err != nil || !ok {
		t.Fatalf("SaveTask = %v, %v", ok, err)
	}
	stored, err := s.Task(ctx, running.ID)
	if err != nil {
		t.Fatal(err)
	}
	finished.Revision = stored.Revision
	if !reflect.DeepEqual(inUTC(stored), inUTC(finished)) {
		t.Fatalf("stored task = %+v\nwant %+v", inUTC(stored), inUTC(finished))
	}
}

func inUTC(t task.Task) task.Task {
	for _, at := range []*time.Time{&t.CreatedAt, &t.CardShownAt, &t.ConfirmedAt, &t.StartedAt, &t.FinishedAt, &t.Progress.At} {
		*at = at.UTC()
	}
	return t
}

func TestATaskMessageIsHandedOutUntilItIsAnsweredAndOnlyTheFirstAnswerCounts(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	owner := addTask(t, s, task.Queued, "")
	relayed := task.Message{TaskID: owner.ID, Text: "先别动迁移", Urgent: true, Workspace: owner.Workspace, ReplyTo: "m1", CreatedAt: taskNow}
	first, err := s.AddTaskMessage(ctx, relayed, task.Task.CheckActive)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTaskMessage(ctx, relayed, task.Task.CheckActive); !errors.Is(err, port.ErrConflict) {
		t.Fatalf("relaying the same QQ message twice = %v, want ErrConflict", err)
	}
	relayed.ReplyTo = "m2"
	second, err := s.AddTaskMessage(ctx, relayed, task.Task.CheckActive)
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		pending, err := s.UnansweredTaskMessages(ctx, owner.ID)
		if err != nil || len(pending) != 2 || pending[0].ID != first.ID || pending[0].Text != "先别动迁移" || !pending[0].Urgent {
			t.Fatalf("unanswered messages = %+v, %v, want both every time until they are answered", pending, err)
		}
	}

	answered, ok, err := s.AnswerTaskMessage(ctx, owner.ID, first.ID, "好的", taskNow)
	if err != nil || !ok || answered.ID != first.ID || answered.Answer != "好的" || answered.ReplyTo != "m1" || answered.Workspace != owner.Workspace {
		t.Fatalf("first answer = %+v, %v, %v, want it with the message to reply to", answered, ok, err)
	}
	if _, ok, err := s.AnswerTaskMessage(ctx, owner.ID, first.ID, "改主意了", taskNow); err != nil || ok {
		t.Fatalf("second answer = %v, %v, want it ignored so that the user is told once", ok, err)
	}
	if _, _, err := s.AnswerTaskMessage(ctx, owner.ID+1, first.ID, "好的", taskNow); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("answer for a message of another task = %v, want ErrNotFound", err)
	}
	if left, err := s.UnansweredTaskMessages(ctx, owner.ID); err != nil || len(left) != 1 || left[0].ID != second.ID {
		t.Fatalf("unanswered messages = %+v, %v, want only the second", left, err)
	}
}

func TestEverySubmissionRelayedFromTheWebIsKeptOnceAndHasNoQQMessageToReplyTo(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	owner := addTask(t, s, task.Running, "")
	relayed := task.Message{TaskID: owner.ID, Text: "先别动迁移", Workspace: plugin.Workspace{Kind: plugin.Private, ID: "u"}, CreatedAt: taskNow}
	for _, key := range []string{"submission-0001-ab", "submission-0002-ab"} {
		relayed.SubmissionKey = key
		if _, err := s.AddTaskMessage(ctx, relayed, task.Task.CheckActive); err != nil {
			t.Fatalf("relaying submission %s from the web = %v, want every submission kept", key, err)
		}
	}
	if _, err := s.AddTaskMessage(ctx, relayed, task.Task.CheckActive); !errors.Is(err, port.ErrConflict) {
		t.Fatalf("relaying the same submission again = %v, want ErrConflict", err)
	}

	pending, err := s.UnansweredTaskMessages(ctx, owner.ID)
	if err != nil || len(pending) != 2 || pending[0].ReplyTo != "" || pending[1].ReplyTo != "" {
		t.Fatalf("unanswered messages = %+v, %v, want both without a message to reply to", pending, err)
	}
}

func TestMessagesStillUnansweredWhenATaskEndsAreAnsweredThatTheTaskEnded(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	ended := taskNow.Add(time.Hour)
	save := func(changed task.Task, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := s.SaveTask(ctx, changed); err != nil || !ok {
			t.Fatalf("SaveTask = %v, %v", ok, err)
		}
	}
	ends := []struct {
		name    string
		running bool
		end     func(owner task.Task)
	}{
		{"a result", true, func(owner task.Task) {
			save(owner.Finish(task.Succeeded, task.Result{Report: "做完了"}, ended))
		}},
		{"a lapsed lease", true, func(task.Task) {
			failLapsed(t, s, ended)
		}},
		{"a cancel while queued", false, func(owner task.Task) {
			save(owner.Cancel(ended))
		}},
	}
	for _, tt := range ends {
		owner := addTask(t, s, task.Queued, "")
		if tt.running {
			owner, _ = claim(t, s, "lease-"+strconv.FormatInt(owner.ID, 10), taskNow.Add(task.LeaseTTL))
		}
		relayed := task.Message{TaskID: owner.ID, Text: "先别动迁移", Workspace: owner.Workspace, ReplyTo: "m1", CreatedAt: taskNow}
		answered, err := s.AddTaskMessage(ctx, relayed, task.Task.CheckActive)
		if err != nil {
			t.Fatal(err)
		}
		relayed.ReplyTo = "m2"
		open, err := s.AddTaskMessage(ctx, relayed, task.Task.CheckActive)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok, err := s.AnswerTaskMessage(ctx, owner.ID, answered.ID, "好的", taskNow); err != nil || !ok {
			t.Fatalf("%s: AnswerTaskMessage = %v, %v", tt.name, ok, err)
		}

		tt.end(owner)

		messages, err := s.RecentTaskMessages(ctx, owner.ID, 10)
		if err != nil {
			t.Fatal(err)
		}
		answers := map[int64]string{}
		for _, m := range messages {
			answers[m.ID] = m.Answer
		}
		if answers[open.ID] != task.UnansweredAtEnd || answers[answered.ID] != "好的" {
			t.Fatalf("%s: answers = %v, want the open message answered with %q and the other one kept", tt.name, answers, task.UnansweredAtEnd)
		}
		if left, err := s.UnansweredTaskMessages(ctx, owner.ID); err != nil || len(left) != 0 {
			t.Fatalf("%s: unanswered messages = %+v, %v, want none", tt.name, left, err)
		}
	}
}

func TestARelayRacingTheEndOfItsTaskIsEitherRefusedOrAnsweredThatTheTaskEnded(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	ended := taskNow.Add(time.Hour)
	running := func() task.Task {
		owner := addTask(t, s, task.Queued, "")
		owner, _ = claim(t, s, "lease-"+strconv.FormatInt(owner.ID, 10), taskNow.Add(task.LeaseTTL))
		return owner
	}
	relay := func(owner task.Task) task.Message {
		return task.Message{TaskID: owner.ID, Text: "先别动迁移", Workspace: owner.Workspace, ReplyTo: "m1", CreatedAt: taskNow}
	}

	t.Run("relay holds the task first", func(t *testing.T) {
		owner := running()
		var finished atomic.Bool
		saved := make(chan error, 1)
		_, err := s.AddTaskMessage(ctx, relay(owner), func(current task.Task) error {
			go func() {
				finish, err := owner.Finish(task.Succeeded, task.Result{Report: "做完了"}, ended)
				if err == nil {
					_, err = s.SaveTask(ctx, finish)
				}
				finished.Store(true)
				saved <- err
			}()
			pgtest.WaitForLockWaiters(t, s.pool, func(waiting int) bool { return waiting > 0 || finished.Load() })
			return current.CheckActive()
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := <-saved; err != nil {
			t.Fatal(err)
		}
		messages, err := s.RecentTaskMessages(ctx, owner.ID, 10)
		if err != nil || len(messages) != 1 || messages[0].Answer != task.UnansweredAtEnd {
			t.Fatalf("messages after the task ended = %+v, %v, want the relay answered that the task ended", messages, err)
		}
	})

	t.Run("the end holds the task first", func(t *testing.T) {
		owner := running()
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, "UPDATE platform.tasks SET status = 'succeeded', finished_at = $2 WHERE id = $1", owner.ID, ended); err != nil {
			t.Fatal(err)
		}
		var finished atomic.Bool
		added := make(chan error, 1)
		go func() {
			_, err := s.AddTaskMessage(ctx, relay(owner), task.Task.CheckActive)
			finished.Store(true)
			added <- err
		}()
		pgtest.WaitForLockWaiters(t, s.pool, func(waiting int) bool { return waiting > 0 || finished.Load() })
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-added; !errors.Is(err, task.ErrNotActive) {
			t.Fatalf("AddTaskMessage after the task ended = %v, want ErrNotActive", err)
		}
		if messages, err := s.RecentTaskMessages(ctx, owner.ID, 10); err != nil || len(messages) != 0 {
			t.Fatalf("messages after the task ended = %+v, %v, want none", messages, err)
		}
	})
}

func TestTheTaskOfAWebsiteIsFoundOnlyInItsWorkspaceAndOnlyOncePublished(t *testing.T) {
	ctx, s := context.Background(), newTasks(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	add := func(published bool, url string) int64 {
		t.Helper()
		added, err := s.AddTask(ctx, task.Task{Text: "做一个网页", Workspace: group, RequesterID: "u", Status: task.Running, CreatedAt: taskNow, WebsiteID: "site", WebsiteURL: url})
		if err != nil {
			t.Fatal(err)
		}
		added.WebsitePublished = published
		if saved, err := s.SaveTask(ctx, added); err != nil || !saved {
			t.Fatalf("SaveTask = %v, %v", saved, err)
		}
		return added.ID
	}
	add(true, "https://a.example")
	changed := add(true, "https://a.example")
	latest := add(true, "https://b.example")
	add(false, "https://b.example")

	for url, want := range map[string]int64{"https://a.example": changed, "https://b.example": latest, "": latest} {
		if id, err := s.WebsiteTask(ctx, group, url); err != nil || id != want {
			t.Errorf("WebsiteTask(%q) = %d, %v, want %d", url, id, err, want)
		}
	}
	for _, other := range []plugin.Workspace{{Kind: plugin.Group, ID: "other"}, {Kind: plugin.Private, ID: "g"}} {
		if id, err := s.WebsiteTask(ctx, other, "https://a.example"); !errors.Is(err, port.ErrNotFound) {
			t.Errorf("WebsiteTask in %+v = %d, %v, want ErrNotFound", other, id, err)
		}
	}
}

func TestAPushIsOfferedToTheRunnerThatDidTheTaskUntilItsFirstResult(t *testing.T) {
	ctx, s := context.Background(), newTasks(t)
	addTask(t, s, task.Queued, "zefiro")
	done, _ := claim(t, s, "lease", taskNow.Add(task.LeaseTTL), "zefiro")
	lease, err := storedLease(s, done.ID)
	if err != nil {
		t.Fatal(err)
	}
	finished, err := done.Finish(task.Succeeded, task.Result{Branch: task.Branch(done.ID), Commits: []string{"feat: 加一个命令"}}, taskNow)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SaveTask(ctx, finished); err != nil || !ok {
		t.Fatalf("SaveTask = %v, %v", ok, err)
	}
	asked, err := s.AddPush(ctx, task.Push{TaskID: done.ID, Repo: "https://code.example/me/b", Branch: "feat/command", RequestedAt: taskNow})
	if err != nil {
		t.Fatal(err)
	}
	offered := func(runner string, since time.Time) []port.WaitingPush {
		t.Helper()
		pushes, err := s.WaitingPushes(ctx, runner, since)
		if err != nil {
			t.Fatal(err)
		}
		return pushes
	}
	before := taskNow.Add(-time.Minute)

	if got, want := offered(lease.RunnerID, before), []port.WaitingPush{{ID: asked.ID, TaskID: done.ID, Target: "zefiro", Repo: "https://code.example/me/b", Branch: "feat/command"}}; !slices.Equal(got, want) {
		t.Fatalf("offered %+v, want %+v", got, want)
	}
	if others, late := offered("another", before), offered(lease.RunnerID, taskNow); len(others) != 0 || len(late) != 0 {
		t.Fatalf("offered %+v to another runner and %+v too late", others, late)
	}
	first := asked.Finish("https://code.example/a/b", "main", "", taskNow)
	for _, result := range []task.Push{first, asked.Finish("", "", "没有权限", taskNow)} {
		if err := s.FinishPush(ctx, result); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := s.Push(ctx, asked.ID)
	stored.RequestedAt, stored.FinishedAt = stored.RequestedAt.UTC(), stored.FinishedAt.UTC()
	first.RequestedAt, first.FinishedAt = first.RequestedAt.UTC(), first.FinishedAt.UTC()
	if err != nil || stored != first || len(offered(lease.RunnerID, before)) != 0 {
		t.Fatalf("stored push = %+v, %v, want the first result %+v and nothing left to push", stored, err, first)
	}
}
