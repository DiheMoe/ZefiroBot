package runner

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

func (h *harness) serve(ctx context.Context) chan error {
	stopped := make(chan error, 1)
	go func() { stopped <- h.runner.Run(ctx) }()
	return stopped
}

func (h *harness) sandbox() *fakeSandbox {
	h.t.Helper()
	select {
	case b := <-h.sandboxes.created:
		return b
	case <-time.After(time.Hour):
		h.t.Fatal("no sandbox was created")
		return nil
	}
}

func (a *fakeAPI) claimsAndReports() (claims, reports int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.claimed), a.registered
}

func finish(t *testing.T, sandbox *fakeSandbox) {
	t.Helper()
	sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("做完了"))
	sandbox.awaitStdinClosed(t)
	sandbox.end(Finished)
}

func TestLeftoverSandboxesAreRemovedBeforeTheFirstClaimAndTheirTasksReportedFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.sandboxes.leftovers = []int64{7}
		ctx, stop := context.WithCancel(t.Context())
		stopped := h.serve(ctx)
		synctest.Wait()
		stop()
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}

		if got, want := h.api.journal.all(), []string{"remove leftovers", "api finish 7", "api claim"}; !slices.Equal(got, want) {
			t.Fatalf("calls = %q, want %q", got, want)
		}
		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusFailed {
			t.Fatalf("results = %+v, want the interrupted task reported as failed", h.api.results)
		}
	})
}

func TestAClaimWhoseAnswerWasLostIsRepeatedWithTheSameLeaseID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.claims = []claimReply{{err: errors.New("connection reset")}, {err: errors.New("bad gateway")}, {task: &develop}, {}, {err: ErrRefused}, {}}
		ctx, stop := context.WithCancel(t.Context())
		stopped := h.serve(ctx)

		started := time.Now()
		sandbox := h.sandbox()
		if waited := time.Since(started); waited != 20*time.Second {
			t.Fatalf("the task was claimed after %s, want one claim every 10 seconds", waited)
		}
		time.Sleep(6 * time.Second)
		synctest.Wait()
		finish(t, sandbox)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		stop()
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}

		ids := make([]string, len(h.api.claimed))
		for i, req := range h.api.claimed {
			if !api.ValidLeaseID(req.ID) || req.Runner != "dev" || req.Version != "test" || !slices.Equal(req.Repos, []string{"ZefiroBot", "ZerinoBot"}) {
				t.Fatalf("claim %d = %+v, want a well-formed lease id with the identity of this runner", i, req)
			}
			ids[i] = req.ID
		}
		if len(ids) != 6 || ids[0] != ids[1] || ids[1] != ids[2] {
			t.Fatalf("lease ids = %q, want the first three claims to repeat one id until an answer arrived", ids)
		}
		if distinct := slices.Compact(slices.Sorted(slices.Values(ids[2:]))); len(distinct) != 4 {
			t.Fatalf("lease ids = %q, want a fresh id after a task, after no task and after a refusal", ids)
		}
		if h.api.renewed != ids[2] {
			t.Fatalf("lease renewed = %q, want the id the task was claimed with, %q", h.api.renewed, ids[2])
		}
	})
}

func TestATaskOfAKindThisRunnerDoesNotKnowIsReportedFailedAtOnceAndNeitherRunNorClaimedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		review := api.Task{ID: 7, Kind: "review", Target: "ZefiroBot", Text: "看看这个分支"}
		h.api.claims = []claimReply{{task: &review, err: ErrUnsupported}}
		ctx, stop := context.WithCancel(t.Context())
		stopped := h.serve(ctx)
		synctest.Wait()

		h.api.set(func(a *fakeAPI) {
			want := []api.ResultRequest{{Status: api.StatusFailed, Failures: []api.Failure{{Kind: api.FailureUnknownKind}}}}
			if !reflect.DeepEqual(a.results, want) {
				t.Errorf("results right after the claim = %+v, want %+v", a.results, want)
			}
		})
		if calls := h.api.journal.sandbox(); slices.ContainsFunc(calls, func(call string) bool { return strings.HasPrefix(call, "create ") }) {
			t.Errorf("sandbox calls = %q, want no sandbox for a task whose deliverable the runner does not know", calls)
		}
		time.Sleep(pollEvery)
		synctest.Wait()
		h.api.set(func(a *fakeAPI) {
			if len(a.claimed) != 2 || a.claimed[0].ID == a.claimed[1].ID {
				t.Errorf("claims = %+v, want the next one to ask for another task under a fresh lease id", a.claimed)
			}
		})
		stop()
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
	})
}

func TestTheRunnerOnlyReportsInWhileItIsFullOrPausedForQuota(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		second, third := api.Task{ID: 8, Kind: api.KindAnalyze, Text: "分析一下"}, api.Task{ID: 9, Kind: api.KindAnalyze, Text: "再分析一下"}
		h.api.claims = []claimReply{{task: &develop}, {task: &second}, {task: &third}}
		ctx, stop := context.WithCancel(t.Context())
		stopped := h.serve(ctx)
		first, other := h.sandbox(), h.sandbox()

		time.Sleep(time.Minute)
		synctest.Wait()
		if claims, reports := h.api.claimsAndReports(); claims != 2 || reports != 6 {
			t.Fatalf("%d claims and %d reports in the first 70 seconds, want no claim beyond the 2 running tasks and a report every 10 seconds instead", claims, reports)
		}

		finish(t, first)
		last := h.sandbox()
		if claims, _ := h.api.claimsAndReports(); claims != 3 {
			t.Fatalf("%d claims, want the third task claimed once a slot was free", claims)
		}
		finish(t, other)
		finish(t, last)
		synctest.Wait()

		h.runner.pause(time.Now().Add(time.Hour))
		claimsBefore, reportsBefore := h.api.claimsAndReports()
		time.Sleep(time.Hour - time.Second)
		synctest.Wait()
		if claims, reports := h.api.claimsAndReports(); claims != claimsBefore || reports < reportsBefore+350 {
			t.Fatalf("%d claims and %d reports during the pause, want only reports", claims-claimsBefore, reports-reportsBefore)
		}
		time.Sleep(11 * time.Second)
		synctest.Wait()
		if claims, _ := h.api.claimsAndReports(); claims == claimsBefore {
			t.Fatal("no claim after the pause ended")
		}

		stop()
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
		if len(h.api.results) != 3 {
			t.Fatalf("results = %+v, want all three tasks reported", h.api.results)
		}
	})
}

func TestATaskHandedOutAsTheRunnerIsToldToStopIsReportedFailedWithoutStartingASandbox(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.claims = []claimReply{{task: &develop}}
		gate := make(chan struct{})
		h.api.claimGate = gate
		ctx, stop := context.WithCancel(t.Context())
		stopped := h.serve(ctx)
		synctest.Wait()
		stop()
		synctest.Wait()
		close(gate)
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}

		if calls := h.api.journal.sandbox(); slices.ContainsFunc(calls, func(call string) bool { return strings.HasPrefix(call, "create ") }) {
			t.Fatalf("sandbox calls = %q, want no sandbox for a task claimed after the runner was told to stop", calls)
		}
		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusFailed || !slices.Equal(h.api.results[0].Failures, []api.Failure{{Kind: api.FailureRunnerStopped}}) {
			t.Fatalf("results = %+v, want the task the main program handed out reported as failed because the runner stopped", h.api.results)
		}
	})
}

func TestNoTaskIsClaimedAfterTheRunnerIsToldToStopEvenWhenTheClaimInFlightOutlastsThePollInterval(t *testing.T) {
	// select 在同时就绪的分支里随机选，缺陷在一轮里只有一半的机会出现，所以重复 20 轮。
	for range 20 {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			h.api.claims = []claimReply{{}, {task: &develop}}
			gate := make(chan struct{})
			h.api.claimGate = gate
			ctx, stop := context.WithCancel(t.Context())
			stopped := h.serve(ctx)
			time.Sleep(5 * time.Second)
			stop()
			time.Sleep(pollEvery)
			close(gate)
			if err := <-stopped; err != nil {
				t.Fatal(err)
			}

			if claims, _ := h.api.claimsAndReports(); claims != 1 || len(h.api.results) != 0 {
				t.Fatalf("%d claims and results %+v, want no claim after the runner was told to stop, which would fail a task that could have waited for the next runner", claims, h.api.results)
			}
		})
	}
}

func TestAClaimWhoseAnswerWasLostIsRetriedEvenWhileTheRunnerIsPaused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.claims = []claimReply{{err: errors.New("connection reset")}, {task: &develop}}
		ctx, stop := context.WithCancel(t.Context())
		stopped := h.serve(ctx)
		synctest.Wait()
		started := time.Now()
		h.runner.pause(started.Add(time.Hour))

		sandbox := h.sandbox()
		h.api.mu.Lock()
		ids := []string{h.api.claimed[0].ID, h.api.claimed[1].ID}
		h.api.mu.Unlock()
		if ids[0] != ids[1] || time.Since(started) >= time.Hour {
			t.Fatalf("lease ids = %q, want the lost claim repeated with the same id", ids)
		}
		finish(t, sandbox)
		stop()
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
	})
}
