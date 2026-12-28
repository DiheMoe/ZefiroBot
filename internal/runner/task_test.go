package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

var develop = api.Task{ID: 7, Kind: api.KindDevelop, Target: "ZefiroBot", Text: "加一个命令"}

func TestATaskGoesFromCreateToRemoveAndReportsWhatTheSandboxLeftBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)

		if got, want := h.api.journal.all(), []string{"create 7", "api renew", "start 7"}; !slices.Equal(got, want) {
			t.Fatalf("calls up to the start = %q, want %q with the cancel check between create and start", got, want)
		}
		wantSpec := SandboxSpec{
			TaskID:     7,
			Kind:       api.KindDevelop,
			Repo:       "/repos/ZefiroBot/.git",
			References: map[string]string{"ZerinoBot": "/repos/ZerinoBot/.git"},
			WorkDir:    filepath.Join(h.data, "tasks", "7", "workspace"),
			Out:        h.out(7),
			Command:    []string{"agent", "--listen"},
			Env:        []string{"AGENT_TOKEN=" + agentToken},
			Memory:     8 << 30,
			CPUs:       4,
			Processes:  4096,
		}
		if !reflect.DeepEqual(sandbox.spec, wantSpec) {
			t.Fatalf("sandbox = %+v\nwant %+v", sandbox.spec, wantSpec)
		}
		prompt := inputText(t, sandbox.nextInput(t))
		if !strings.Contains(prompt, "开发任务") || !strings.HasSuffix(prompt, "加一个命令") {
			t.Fatalf("first message to the coding agent = %q, want the kind of task and then its text", prompt)
		}

		sandbox.emit(inputRead(prompt), calling("Bash", "go test ./..."), saying("测试过了，令牌是 "+agentToken))
		time.Sleep(6 * time.Second)
		synctest.Wait()
		h.api.set(func(a *fakeAPI) {
			want := []api.Event{
				{Type: api.EventToolCall, Tool: "Bash", Detail: "go test ./..."},
				{Type: api.EventSaid, Text: "测试过了，令牌是 " + redact.Hidden},
				{Type: api.EventUsage, Turns: 2},
			}
			if len(a.reports) != 1 || !reflect.DeepEqual(a.reports[0], want) {
				t.Fatalf("progress reported = %+v, want one batch %+v", a.reports, want)
			}
		})

		sandbox.commits = &Commits{Titles: []string{"feat: 加一个命令", "fix: 去掉 " + agentToken}, DiffStat: DiffStat{Files: 2, Added: 9}}
		sandbox.patch = "diff --git a/draft b/draft\n"
		sandbox.emit(turnEnded("做完了，令牌是 " + agentToken))
		sandbox.awaitStdinClosed(t)
		time.Sleep(90 * time.Second)
		synctest.Wait()
		renewedBeforeExit := h.api.renewals
		sandbox.end(Finished)
		h.wait()

		if got, want := h.api.journal.sandbox(), []string{"create 7", "start 7", "wait 7", "remove 7", "store 7 in ZefiroBot.git"}; !slices.Equal(got, want) {
			t.Fatalf("sandbox calls = %q, want %q with the commits stored only once the sandbox is gone", got, want)
		}
		want := api.ResultRequest{
			Status:       api.StatusSucceeded,
			Branch:       "task/7",
			Commits:      []string{"feat: 加一个命令", "fix: 去掉 " + redact.Hidden},
			DiffStat:     api.DiffStat{Files: 2, Added: 9},
			Report:       "做完了，令牌是 " + redact.Hidden,
			PatchPath:    "tasks/7/uncommitted.patch",
			CostMicroUSD: 250000,
			Turns:        3,
			DurationMS:   96000,
		}
		if len(h.api.results) != 1 || !reflect.DeepEqual(h.api.results[0], want) {
			t.Fatalf("results = %+v\nwant one %+v", h.api.results, want)
		}
		if patch, err := os.ReadFile(filepath.Join(h.data, "tasks", "7", "uncommitted.patch")); err != nil || string(patch) != "diff --git a/draft b/draft\n" {
			t.Fatalf("saved patch = %q, %v, want the uncommitted changes kept in the task directory", patch, err)
		}
		if _, err := os.Stat(h.out(7)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("output directory after the task: %v, want it removed", err)
		}
		if renewedBeforeExit < 18 || h.api.renewals != renewedBeforeExit+1 {
			t.Fatalf("lease renewed %d times in 96 seconds and %d times after the sandbox exited, want it renewed every 5 seconds until then and once more for the messages left at the end", renewedBeforeExit, h.api.renewals-renewedBeforeExit)
		}
	})
}

func TestATaskCancelledBeforeItsSandboxStartsIsRemovedWithoutEverStarting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.cancel = true
		h.run(t.Context(), develop)
		h.wait()

		if got, want := h.api.journal.all(), []string{"create 7", "api renew", "remove 7", "api finish 7"}; !slices.Equal(got, want) {
			t.Fatalf("calls = %q, want %q", got, want)
		}
		if want := []api.ResultRequest{{Status: api.StatusCanceled}}; !reflect.DeepEqual(h.api.results, want) {
			t.Fatalf("results = %+v, want %+v", h.api.results, want)
		}
	})
}

func TestCancellingARunningTaskInterruptsItThenClosesStdinThenInterruptsTheSandboxThenKillsItOnTimeEvenWithASlowMainProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.nextInput(t)
		sandbox.emit(saying("正在改代码"))
		sandbox.patch = "diff --git a/half b/half\n"

		h.api.set(func(a *fakeAPI) { a.cancel = true })
		if interrupt := sandbox.nextInput(t); interrupt != told(cancelText, true) {
			t.Fatalf("line written on cancel = %s, want an urgent message telling the coding agent to stop", interrupt)
		}
		h.api.set(func(a *fakeAPI) { a.delay = 20 * time.Second })
		sandbox.awaitStdinClosed(t)
		closed := time.Now()
		h.wait()

		interrupted, killed := sandbox.interrupted, sandbox.killed
		if interrupted.Sub(closed) != 30*time.Second || killed.Sub(interrupted) != time.Minute {
			t.Fatalf("interrupted %s after stdin was closed and killed %s after that, want 30s and 1m", interrupted.Sub(closed), killed.Sub(interrupted))
		}
		calls := h.api.journal.sandbox()
		if want := []string{"interrupt 7", "kill 7", "wait 7", "remove 7"}; !slices.Equal(calls[len(calls)-4:], want) {
			t.Fatalf("last sandbox calls = %q, want %q", calls[len(calls)-4:], want)
		}
		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusCanceled || h.api.results[0].PatchPath == "" {
			t.Fatalf("results = %+v, want one cancelled result that kept the uncommitted changes", h.api.results)
		}
	})
}

func TestATaskWhoseWorkMayNotBeSavedSaysSoHoweverItEnded(t *testing.T) {
	tests := []struct {
		name   string
		result string
		cancel bool
		ending Ending
		status string
		noted  bool
	}{
		{"canceled and not packed", "", true, NotSaved, api.StatusCanceled, true},
		{"finished and not packed", "做完了", false, NotSaved, api.StatusFailed, true},
		{"asking and not packed", questionMark + "\n旧表要不要删？", false, NotSaved, api.StatusFailed, true},
		{"never prepared", "", false, NotPrepared, api.StatusFailed, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				sandbox := h.start(t.Context(), develop)
				said := sandbox.nextInput(t)
				if tt.result != "" {
					sandbox.emit(inputRead(inputText(t, said)), turnEnded(tt.result))
				}
				if tt.cancel {
					h.api.set(func(a *fakeAPI) { a.cancel = true })
					sandbox.awaitStdinClosed(t)
				}
				sandbox.end(tt.ending)
				h.wait()

				if len(h.api.results) != 1 || h.api.results[0].Status != tt.status || slices.Contains(h.api.results[0].Failures, api.Failure{Kind: api.FailureMayBeIncomplete}) != tt.noted {
					t.Fatalf("results = %+v, want one %s result that says the work may be lost = %v", h.api.results, tt.status, tt.noted)
				}
			})
		})
	}
}

func TestACancelThatArrivesAfterTheResultDoesNotChangeTheOutcome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("做完了"))
		sandbox.awaitStdinClosed(t)

		h.api.set(func(a *fakeAPI) { a.cancel = true })
		time.Sleep(heartbeatEvery + syncEvery + time.Second)
		synctest.Wait()
		sandbox.end(Finished)
		h.wait()

		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusSucceeded {
			t.Fatalf("results = %+v, want the finished task reported as succeeded", h.api.results)
		}
	})
}

func TestATaskThatGoesQuietOrRunsTooLongIsStoppedAsTimedOut(t *testing.T) {
	tests := []struct {
		name      string
		eventGap  time.Duration
		events    int
		stoppedAt time.Duration
		failure   api.Failure
	}{
		{name: "idle", eventGap: time.Minute, events: 3, stoppedAt: 3*time.Minute + 20*time.Minute, failure: api.Failure{Kind: api.FailureIdle, LimitMS: 20 * 60 * 1000}},
		{name: "too long", eventGap: 10 * time.Minute, events: 30, stoppedAt: 4 * time.Hour, failure: api.Failure{Kind: api.FailureTooLong, LimitMS: 4 * 60 * 60 * 1000}},
	}
	for _, tt := range tests {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			started := time.Now()
			sandbox := h.start(t.Context(), develop)
			sandbox.nextInput(t)
			quiet := make(chan struct{})
			go func() {
				defer close(quiet)
				for range tt.events {
					select {
					case <-sandbox.stdinClosed:
						return
					case <-time.After(tt.eventGap):
						sandbox.emit(saying("还在干活"))
					}
				}
			}()

			if line := sandbox.nextInput(t); line != told(timeoutText, true) {
				t.Fatalf("%s: line written at the timeout = %s, want an urgent message telling the coding agent to stop", tt.name, line)
			}
			sandbox.awaitStdinClosed(t)
			if stopped := time.Since(started); stopped != tt.stoppedAt {
				t.Fatalf("%s: stopped after %s, want %s", tt.name, stopped, tt.stoppedAt)
			}
			<-quiet
			sandbox.end(Finished)
			h.wait()
			if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusTimedOut || !slices.Equal(h.api.results[0].Failures, []api.Failure{tt.failure}) {
				t.Fatalf("%s: results = %+v, want one timed out because of %+v", tt.name, h.api.results, tt.failure)
			}
		})
	}
}

func TestAMessageOfferedOnEveryPollIsWrittenOnceAndAnsweredOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.offered = []api.Message{{ID: 5, Text: "先别动迁移", Urgent: true, Source: api.SourceRelay}, {ID: 6, Text: "顺便更新 README", Source: api.SourceRelay}}
		sandbox := h.start(t.Context(), develop)
		prompt := inputText(t, sandbox.nextInput(t))

		first, second := sandbox.nextInput(t), sandbox.nextInput(t)
		if first != told(messageHeaders[api.SourceRelay]+"先别动迁移", true) || second != told(messageHeaders[api.SourceRelay]+"顺便更新 README", false) {
			t.Fatalf("relayed lines = %s%s, want both messages under the header, the urgent one with priority now", first, second)
		}
		sandbox.emit(inputRead(prompt), inputRead(messageHeaders[api.SourceRelay]+"先别动迁移"), saying("好的，迁移我不动。"), saying("接着干活。"))
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if len(sandbox.stdin) != 0 {
			t.Fatalf("a message offered again was written again: %s", <-sandbox.stdin)
		}

		sandbox.emit(turnEnded("做完了"))
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		sandbox.end(Finished)
		h.wait()
		want := []answer{{messageID: 5, text: "好的，迁移我不动。"}, {messageID: 6, text: notDelivered}}
		if !reflect.DeepEqual(h.api.answers, want) {
			t.Fatalf("answers = %+v, want %+v, each handed in once", h.api.answers, want)
		}
	})
}

func TestStdinStaysOpenAfterAResultWhileAMessageIsUnreadButNotForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.offered = []api.Message{{ID: 5, Text: "换个做法", Urgent: true, Source: api.SourceRelay}}
		sandbox := h.start(t.Context(), develop)
		prompt := inputText(t, sandbox.nextInput(t))
		sandbox.emit(inputRead(prompt))
		sandbox.nextInput(t)

		sandbox.emit(failing(""))
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if !sandbox.stdinIsOpen() {
			t.Fatal("stdin was closed at the result of the interrupted turn, before the coding agent read the urgent message")
		}
		sandbox.emit(inputRead(messageHeaders[api.SourceRelay]+"换个做法"), saying("好，换一个做法。"), turnEnded("按新的做法做完了"))
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		h.wait()

		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusSucceeded || h.api.results[0].Report != "按新的做法做完了" {
			t.Fatalf("results = %+v, want the last result event to decide the outcome", h.api.results)
		}
		if want := []answer{{messageID: 5, text: "好，换一个做法。"}}; !reflect.DeepEqual(h.api.answers, want) {
			t.Fatalf("answers = %+v, want %+v", h.api.answers, want)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.offered = []api.Message{{ID: 5, Text: "这句话没有人读", Source: api.SourceRelay}}
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))))
		sandbox.nextInput(t)

		sandbox.emit(turnEnded("做完了"))
		finished := time.Now()
		sandbox.awaitStdinClosed(t)
		if waited := time.Since(finished); waited < time.Minute || waited > time.Minute+5*time.Second {
			t.Fatalf("stdin was closed %s after the result, want about a minute of waiting for the unread message", waited)
		}
		sandbox.end(Finished)
		h.wait()
		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusSucceeded {
			t.Fatalf("results = %+v, want the task still succeeded", h.api.results)
		}
		if want := []answer{{messageID: 5, text: notDelivered}}; !reflect.DeepEqual(h.api.answers, want) {
			t.Fatalf("answers = %+v, want %+v", h.api.answers, want)
		}
	})
}

func TestTheFinalAnswerKeepsTheTextOfEveryResultInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.offered = []api.Message{{ID: 5, Text: "进度怎么样了", Source: api.SourceRelay}}
		sandbox := h.start(t.Context(), api.Task{ID: 8, Kind: api.KindAnalyze, Text: "分析一下"})
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))))
		relay := inputText(t, sandbox.nextInput(t))

		sandbox.emit(turnEnded("分析报告：一切正常"))
		sandbox.emit(inputRead(relay), saying("报告已经写完了"), turnEnded("报告已经写完了"))
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		h.wait()

		if len(h.api.results) != 1 || h.api.results[0].Report != "分析报告：一切正常\n\n报告已经写完了" {
			t.Fatalf("results = %+v, want the first result and the reply to the later message both in the report", h.api.results)
		}
	})
}

func TestALeaseThatIsGoneStopsTheSandboxAndNoResultIsSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.nextInput(t)
		h.api.set(func(a *fakeAPI) { a.renewErr = ErrGone })
		h.wait()

		calls := h.api.journal.sandbox()
		if want := []string{"kill 7", "wait 7", "remove 7"}; !slices.Equal(calls[len(calls)-3:], want) {
			t.Fatalf("last sandbox calls = %q, want %q", calls[len(calls)-3:], want)
		}
		if len(h.api.results) != 0 || slices.Contains(h.api.journal.all(), "api finish 7") {
			t.Fatalf("results = %+v, want none for a task the main program has already ended", h.api.results)
		}
	})
}

func TestStoppingTheRunnerTellsTheCodingAgentToStopKeepsTheCommitsItHasMadeAndRemovesTheSandbox(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		ctx, stop := context.WithCancel(t.Context())
		sandbox := h.start(ctx, develop)
		sandbox.nextInput(t)
		sandbox.emit(saying("正在改代码"))
		synctest.Wait()
		stop()

		select {
		case <-sandbox.stdinClosed:
		case <-sandbox.exited:
			t.Fatal("the sandbox was killed as soon as the runner was told to stop, before it could pack the commits of the coding agent")
		}
		if line := sandbox.nextInput(t); line != told(stoppingText, true) {
			t.Fatalf("line written when the runner was told to stop = %s, want an urgent message telling the coding agent to stop", line)
		}
		sandbox.commits = &Commits{Titles: []string{"feat: 加一个命令"}}
		sandbox.patch = "diff --git a/half b/half\n"
		sandbox.end(Finished)
		h.wait()

		want := api.ResultRequest{
			Status:    api.StatusFailed,
			Failures:  []api.Failure{{Kind: api.FailureRunnerStopped}},
			Branch:    "task/7",
			Commits:   []string{"feat: 加一个命令"},
			PatchPath: "tasks/7/uncommitted.patch",
			Turns:     1,
		}
		if len(h.api.results) != 1 || !reflect.DeepEqual(h.api.results[0], want) {
			t.Fatalf("results = %+v\nwant one %+v, failed because the runner stopped and with the commits and the uncommitted changes kept", h.api.results, want)
		}
		if calls := h.api.journal.sandbox(); !slices.Contains(calls, "remove 7") {
			t.Fatalf("sandbox calls = %q, want the sandbox, which holds the token of the coding agent, removed", calls)
		}
	})
}

func TestStoppingTheRunnerTellsTheCodingAgentAtOnceEvenWhileASyncWaitsForASlowMainProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		ctx, stop := context.WithCancel(t.Context())
		sandbox := h.start(ctx, develop)
		sandbox.nextInput(t)
		sandbox.emit(saying("正在改代码"))
		h.api.set(func(a *fakeAPI) { a.delay = 20 * time.Second })
		time.Sleep(syncEvery + time.Second)
		stop()
		stopped := time.Now()

		if line := sandbox.nextInput(t); line != told(stoppingText, true) || time.Since(stopped) != 0 {
			t.Errorf("line written %s after the runner was told to stop = %s, want the urgent message telling the coding agent to stop at once although a sync was waiting for the main program", time.Since(stopped), line)
		}
		sandbox.end(Finished)
		h.wait()
	})
}

func TestARejectedQuotaFailsTheTaskAndPausesTheRunnerUntilTheQuotaResets(t *testing.T) {
	tests := []struct {
		name     string
		resetsIn time.Duration
		paused   time.Duration
	}{
		{"with a reset time", 3 * time.Hour, 3 * time.Hour},
		{"without a reset time", 0, 10 * time.Minute},
		{"with a forged reset time far away", 365 * 24 * time.Hour, 7 * 24 * time.Hour},
	}
	for _, tt := range tests {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			sandbox := h.start(t.Context(), develop)
			sandbox.nextInput(t)
			limit := Event{Kind: OutOfQuota}
			reason := api.Failure{Kind: api.FailureOutOfQuota}
			if tt.resetsIn > 0 {
				limit.ResetsAt = time.Now().Add(tt.resetsIn)
				reason.ResetsAtUnix = limit.ResetsAt.Unix()
			}
			rejected := time.Now()
			sandbox.emit(eventLine(limit), failing("usage limit reached"))
			sandbox.awaitStdinClosed(t)
			sandbox.end(AgentFailed)
			h.wait()

			if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusFailed || !slices.Equal(h.api.results[0].Failures, []api.Failure{reason}) {
				t.Fatalf("%s: results = %+v, want the task failed because of %+v", tt.name, h.api.results, reason)
			}
			if !h.runner.paused() {
				t.Fatalf("%s: the runner is not paused right after the quota was rejected", tt.name)
			}
			time.Sleep(time.Until(rejected.Add(tt.paused)) - time.Second)
			if !h.runner.paused() {
				t.Fatalf("%s: the runner stopped pausing before %s had passed", tt.name, tt.paused)
			}
			time.Sleep(time.Second)
			if h.runner.paused() {
				t.Fatalf("%s: the runner is still paused %s after the quota was rejected", tt.name, tt.paused)
			}
		})
	}
}

func TestAResultIsSentAgainUntilTheMainProgramAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.finishErrs = []error{errors.New("bad gateway"), errors.New("timeout")}
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("做完了"))
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		delivering := time.Now()
		h.wait()

		attempts := 0
		for _, call := range h.api.journal.all() {
			if call == "api finish 7" {
				attempts++
			}
		}
		if attempts != 3 || len(h.api.results) != 1 || time.Since(delivering) != 10*time.Second {
			t.Fatalf("%d attempts in %s, results = %+v, want the same result sent every 5 seconds until it was accepted", attempts, time.Since(delivering), h.api.results)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.finishErrs = []error{ErrConflict}
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("做完了"))
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		h.wait()
		if len(h.api.results) != 0 {
			t.Fatalf("results = %+v, want a result the main program refused not sent again", h.api.results)
		}
	})
}

func TestWhileTheRunnerStopsAResultThatFailsIsSentAgainButOnlyUntilTheGraceRunsOut(t *testing.T) {
	stopping := func(t *testing.T, h *harness) time.Time {
		ctx, stop := context.WithCancel(t.Context())
		sandbox := h.start(ctx, develop)
		sandbox.nextInput(t)
		stop()
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		delivering := time.Now()
		h.wait()
		return delivering
	}

	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.finishErrs = []error{errors.New("bad gateway")}
		stopping(t, h)
		if len(h.api.results) != 1 || !slices.Equal(h.api.results[0].Failures, []api.Failure{{Kind: api.FailureRunnerStopped}}) {
			t.Fatalf("results = %+v, want the result of the interrupted task delivered on the second attempt", h.api.results)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.finishErrs = slices.Repeat([]error{errors.New("bad gateway")}, 1000)
		if waited := time.Since(stopping(t, h)); waited > finishGrace {
			t.Fatalf("the runner kept sending the result for %s after it was told to stop, want at most %s", waited, finishGrace)
		}
	})
}

func TestASandboxThatCannotBeKilledIsStillRemovedAndTheTaskEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.killErr = errors.New("daemon is busy")
		sandbox.nextInput(t)
		h.api.set(func(a *fakeAPI) { a.cancel = true })
		h.wait()

		if !slices.Contains(h.api.journal.sandbox(), "remove 7") {
			t.Fatalf("sandbox calls = %q, want the sandbox removed", h.api.journal.sandbox())
		}
		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusFailed {
			t.Fatalf("results = %+v, want one failed result", h.api.results)
		}
	})
}

func TestATaskThatPanicsIsReportedFailedAfterItsSandboxIsRemovedInsteadOfCrashingTheRunner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.reportPanic = true
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), calling("Bash", "go test ./..."))
		h.wait()

		calls := h.api.journal.all()
		removed := slices.Index(calls, "remove 7")
		if removed < 0 || !slices.Contains(calls[removed:], "api finish 7") {
			t.Fatalf("calls = %q, want the sandbox removed and then the result sent", calls)
		}
		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusFailed || !slices.Equal(h.api.results[0].Failures, []api.Failure{{Kind: api.FailureRunnerPanicked}}) {
			t.Fatalf("results = %+v, want one failed result whose reason carries no stack", h.api.results)
		}
	})
}

func TestAnAnswerThatCannotBeDeliveredDoesNotHoldBackTheResultForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.answerErr = errors.New("bad gateway")
		h.api.offered = []api.Message{{ID: 5, Text: "没人读", Source: api.SourceRelay}}
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))))
		sandbox.nextInput(t)
		sandbox.emit(turnEnded("做完了"))
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		h.wait()

		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusSucceeded {
			t.Fatalf("results = %+v, want the result sent after the answer was given up", h.api.results)
		}
	})
}

func TestALineOverTheLimitIsSkippedAndTheNextLinesAreStillRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.nextInput(t)
		chunk := []byte(strings.Repeat("x", 1<<20))
		for range 17 {
			sandbox.frames <- Frame{Data: chunk}
		}
		sandbox.frames <- Frame{Data: []byte("\n")}
		sandbox.emit(saying("巨大的一行之后的话"))
		time.Sleep(6 * time.Second)
		synctest.Wait()

		h.api.set(func(a *fakeAPI) {
			if len(a.reports) != 1 || !slices.ContainsFunc(a.reports[0], func(e api.Event) bool { return e.Text == "巨大的一行之后的话" }) {
				t.Fatalf("reports = %+v, want the line after the oversized one read", a.reports)
			}
		})
		sandbox.end(Finished)
		h.wait()
	})
}

func TestAStopWhileAnswersAreBeingSentDoesNotWaitForTheRestOfThemBeforeSendingTheResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.answerErr = errors.New("timeout")
		h.api.answerDelay = time.Minute
		h.api.offered = []api.Message{{ID: 5, Text: "没人读", Source: api.SourceRelay}, {ID: 6, Text: "也没人读", Source: api.SourceRelay}, {ID: 7, Text: "还是没人读", Source: api.SourceRelay}}
		ctx, stop := context.WithCancel(t.Context())
		sandbox := h.start(ctx, develop)
		for range 4 {
			sandbox.nextInput(t)
		}
		sandbox.end(Finished)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		stop()
		stopped := time.Now()
		h.wait()

		if took := time.Since(stopped); len(h.api.results) != 1 || took > answerGrace {
			t.Fatalf("results = %+v sent %s after the stop, want the result sent within %s although answers were still hanging when the runner was told to stop", h.api.results, took, answerGrace)
		}
	})
}

func TestAQuestionKeepsStdinOpenIsPostedUntilTakenAndStaysOutOfTheFinalAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.askErrs = []error{errors.New("bad gateway")}
		sandbox := h.start(t.Context(), develop)
		question := "旧表要不要删？\n1. 删\n2. 留着\n推荐 2，因为还有人在读。" + strings.Repeat("长", api.MaxQuestionRunes)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("[需要决定]\n"+question))
		time.Sleep(time.Minute)
		synctest.Wait()

		if !sandbox.stdinIsOpen() {
			t.Fatal("stdin was closed after a question, want it kept open for the answer")
		}
		posted := string([]rune(question)[:api.MaxQuestionRunes])
		h.api.set(func(a *fakeAPI) {
			if !slices.Equal(a.asks, []string{posted, posted}) {
				t.Fatalf("%d questions posted, want the question cut to %d characters and posted again after the failed attempt", len(a.asks), api.MaxQuestionRunes)
			}
			a.offered = []api.Message{{ID: 5, Text: "留着", Source: api.SourceUser}}
		})
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), saying("好，旧表留着。"), turnEnded("做完了，旧表留着"))
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		h.wait()

		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusSucceeded || h.api.results[0].Report != "做完了，旧表留着" {
			t.Fatalf("results = %+v, want a success whose report leaves out the question", h.api.results)
		}
	})
}

func TestAQuestionIsNotPostedAgainOnceItsAnswerIsHere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.askErrs, h.api.askDelay = []error{errors.New("the response was lost")}, 20*time.Second
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("[需要决定]\n旧表要不要删？"))
		time.Sleep(10 * time.Second)
		synctest.Wait()
		h.api.set(func(a *fakeAPI) {
			if len(a.asks) != 1 {
				t.Fatalf("the question was posted %d times while the first response was on its way, want once", len(a.asks))
			}
			a.offered = []api.Message{{ID: 5, Text: "留着", Source: api.SourceUser}}
		})
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), saying("好"), turnEnded("做完了"))
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		h.wait()

		if len(h.api.asks) != 1 {
			t.Fatalf("the question was posted %d times, want once because its answer had arrived", len(h.api.asks))
		}
	})
}

func TestNeitherTimeoutRunsWhileAQuestionWaitsForItsAnswerEvenWhenASubagentSpeaks(t *testing.T) {
	tests := []struct {
		name      string
		before    time.Duration
		busyAfter bool
		stoppedIn time.Duration
	}{
		{name: "idle", stoppedIn: 20 * time.Minute},
		{name: "too long", before: 3 * time.Hour, busyAfter: true, stoppedIn: time.Hour},
	}
	for _, tt := range tests {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			sandbox := h.start(t.Context(), develop)
			sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))))
			for range tt.before / (10 * time.Minute) {
				time.Sleep(10 * time.Minute)
				sandbox.emit(saying("还在干活"))
			}
			sandbox.emit(turnEnded("[需要决定]\n旧表要不要删？"))
			time.Sleep(time.Hour)
			sandbox.emit(eventLine(Event{Kind: Worked, FromSubagent: true, Text: "后台的子代理查完了"}))
			time.Sleep(time.Hour)
			synctest.Wait()
			if !sandbox.stdinIsOpen() || len(sandbox.stdin) != 0 {
				t.Fatalf("%s: the task was stopped while it waited 2 hours for an answer", tt.name)
			}

			h.api.set(func(a *fakeAPI) { a.offered = []api.Message{{ID: 5, Text: "留着", Source: api.SourceUser}} })
			sandbox.nextInput(t)
			answered := time.Now()
			quiet := make(chan struct{})
			go func() {
				defer close(quiet)
				for tt.busyAfter {
					select {
					case <-sandbox.stdinClosed:
						return
					case <-time.After(10 * time.Minute):
						sandbox.emit(saying("接着干活"))
					}
				}
			}()
			if line := sandbox.nextInput(t); line != told(timeoutText, true) {
				t.Fatalf("%s: line written after the answer = %s, want the timeout", tt.name, line)
			}
			if stopped := time.Since(answered); stopped > tt.stoppedIn || stopped < tt.stoppedIn-syncEvery {
				t.Fatalf("%s: stopped %s after the answer was written, want %s less the moments before the question was posted", tt.name, stopped, tt.stoppedIn)
			}
			sandbox.awaitStdinClosed(t)
			<-quiet
			sandbox.end(Finished)
			h.wait()
			if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusTimedOut {
				t.Fatalf("%s: results = %+v, want one timed out", tt.name, h.api.results)
			}
		})
	}
}

func TestAnAnswerToAQuestionIsWrittenUnderTheHeaderOfItsSourceAndNotAnsweredBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("[需要决定]\n先做哪个？"))
		h.api.set(func(a *fakeAPI) { a.offered = []api.Message{{ID: 5, Text: "先做 A", Source: api.SourceUser}} })
		agent := sandbox.nextInput(t)
		if agent != told("[超级用户的决定]\n先做 A", false) {
			t.Fatalf("answer of the agent written as %s, want it under its header", agent)
		}

		sandbox.emit(inputRead(inputText(t, agent)), saying("好，先做 A。"), turnEnded("[需要决定]\n旧表要不要删？"))
		h.api.set(func(a *fakeAPI) {
			a.offered = append(a.offered, api.Message{ID: 6, Text: "留着", Source: api.SourceUser}, api.Message{ID: 7, Text: "进度怎么样了", Source: api.SourceRelay})
		})
		user, relay := sandbox.nextInput(t), sandbox.nextInput(t)
		if user != told("[超级用户的决定]\n留着", false) || relay != told(messageHeaders[api.SourceRelay]+"进度怎么样了", false) {
			t.Fatalf("lines written = %s%s, want the decision of the super user and the relayed message each under its own header", user, relay)
		}
		sandbox.emit(inputRead(inputText(t, user)), inputRead(inputText(t, relay)), saying("A 做完了，旧表留着。"), turnEnded("做完了"))
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		h.wait()

		if want := []answer{{messageID: 7, text: "A 做完了，旧表留着。"}}; !reflect.DeepEqual(h.api.answers, want) {
			t.Fatalf("answers = %+v, want %+v, the answers to questions not answered back", h.api.answers, want)
		}
	})
}

func TestAMessageFromASourceThisRunnerDoesNotKnowFailsTheTaskAndKeepsItsCommits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("[需要决定]\n旧表要不要删？"))
		h.api.set(func(a *fakeAPI) { a.renewErr = ErrUnsupported })

		if line := sandbox.nextInput(t); line != told(unknownSourceText, true) {
			t.Fatalf("line written = %s, want an urgent message telling the coding agent to stop", line)
		}
		sandbox.awaitStdinClosed(t)
		sandbox.commits = &Commits{}
		sandbox.end(Finished)
		h.wait()

		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusFailed || !slices.Equal(h.api.results[0].Failures, []api.Failure{{Kind: api.FailureUnknownSource}}) || h.api.results[0].Branch != "task/7" {
			t.Fatalf("results = %+v, want one failed result that keeps the branch", h.api.results)
		}
	})
}

func TestTheEleventhQuestionIsAnsweredByTheRunnerWithoutPostingIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))))
		var asked []string
		for i := range 10 {
			question := fmt.Sprintf("第 %d 个问题", i+1)
			asked = append(asked, question)
			sandbox.emit(turnEnded("[需要决定]\n" + question))
			h.api.set(func(a *fakeAPI) {
				a.offered = append(a.offered, api.Message{ID: int64(i + 1), Text: "按你的推荐", Source: api.SourceUser})
			})
			sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))))
		}

		sandbox.emit(turnEnded("[需要决定]\n第 11 个问题"))
		if line := sandbox.nextInput(t); line != told("[Runner 的回答]\n提问的次数用完了，按你的推荐做，并在报告里写明。", false) {
			t.Fatalf("line written at the 11th question = %s, want the runner to answer that the questions are used up", line)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		h.api.set(func(a *fakeAPI) {
			if !slices.Equal(a.asks, asked) {
				t.Fatalf("questions posted = %q, want only the first 10", a.asks)
			}
		})
		sandbox.end(Finished)
		h.wait()
	})
}

func TestAQuestionTheMainProgramRefusesIsAnsweredByTheRunnerInsteadOfWaitingForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.askErrs = []error{ErrRefused}
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("[需要决定]\n旧表要不要删？"))

		if line := sandbox.nextInput(t); line != told("[Runner 的回答]\n问题没能交给主程序，按你的推荐做，并在报告里写明。", false) {
			t.Fatalf("line written after the question was refused = %s, want the runner to tell the coding agent to go with its recommendation", line)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		h.api.set(func(a *fakeAPI) {
			if len(a.asks) != 1 {
				t.Fatalf("question posted %d times, want once and not again after the refusal", len(a.asks))
			}
		})
		sandbox.end(Finished)
		h.wait()
	})
}

func TestTheIdleTimeoutKeepsRunningWhileAQuestionCannotBePosted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.api.askErrs = slices.Repeat([]error{errors.New("404 page not found")}, 1000)
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("[需要决定]\n旧表要不要删？"))
		asked := time.Now()

		if line := sandbox.nextInput(t); line != told(timeoutText, true) {
			t.Fatalf("line written while the question could not be posted = %s, want the timeout", line)
		}
		if stopped := time.Since(asked); stopped != 20*time.Minute {
			t.Fatalf("stopped %s after the question, want the idle timeout of 20 minutes", stopped)
		}
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		h.wait()
		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusTimedOut {
			t.Fatalf("results = %+v, want one timed out", h.api.results)
		}
	})
}

func TestACodingAgentThatExitsWhileItsQuestionWaitsFailsTheTask(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("[需要决定]\n旧表要不要删？"))
		time.Sleep(time.Minute)
		synctest.Wait()

		sandbox.end(Finished)
		h.wait()
		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusFailed {
			t.Fatalf("results = %+v, want the task failed because the coding agent left without its answer", h.api.results)
		}
	})
}
