package runner

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

func TestWorkThatCannotBeSavedStaysInTheOutputDirectoryAndTheTaskFails(t *testing.T) {
	lost := errors.New("磁盘满了")
	tests := []struct {
		name    string
		prepare func(*fakeSandbox)
		want    api.ResultRequest
	}{
		{"commits that cannot be read", func(b *fakeSandbox) { b.commitsErr = lost }, api.ResultRequest{Status: api.StatusFailed, Failures: []api.Failure{{Kind: api.FailureCommitsNotStored, Path: "tasks/7/out"}}}},
		{"commits that cannot be stored", func(b *fakeSandbox) {
			b.commits, b.storeErr = &Commits{Titles: []string{"feat: 加一个命令"}}, lost
		}, api.ResultRequest{Status: api.StatusFailed, Failures: []api.Failure{{Kind: api.FailureCommitsNotStored, Path: "tasks/7/out"}}, Commits: []string{"feat: 加一个命令"}}},
		{"a patch that cannot be saved", func(b *fakeSandbox) { b.patchErr = lost }, api.ResultRequest{Status: api.StatusFailed, Failures: []api.Failure{{Kind: api.FailurePatchNotSaved, Path: "tasks/7/out"}}}},
	}
	for _, tt := range tests {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			sandbox := h.start(t.Context(), api.Task{ID: 7, Target: "ZefiroBot", Text: "加一个命令"})
			sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("做完了"))
			sandbox.awaitStdinClosed(t)
			tt.prepare(sandbox)
			sandbox.end(Finished)
			h.wait()

			tt.want.Report, tt.want.CostMicroUSD, tt.want.Turns = "做完了", restedUsage.CostMicroUSD, restedUsage.Turns
			if len(h.api.results) != 1 || !reflect.DeepEqual(h.api.results[0], tt.want) {
				t.Errorf("%s: results = %+v\nwant one %+v", tt.name, h.api.results, tt.want)
			}
			if _, err := os.Stat(h.out(7)); err != nil {
				t.Errorf("%s: output directory: %v, want it kept", tt.name, err)
			}
		})
	}
}

func TestATaskNumberThatAlreadyHasATaskDirectoryFailsAtOnceAndLeavesTheEarlierFilesAlone(t *testing.T) {
	for _, earlier := range []string{filepath.Join("out", "result.bundle"), "uncommitted.patch"} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			path := filepath.Join(h.data, "tasks", "7", earlier)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("上一个 7 号任务留下的"), 0o644); err != nil {
				t.Fatal(err)
			}
			h.run(t.Context(), develop)
			h.wait()

			if calls := h.api.journal.sandbox(); slices.ContainsFunc(calls, func(call string) bool { return strings.HasPrefix(call, "create ") }) {
				t.Fatalf("%s left behind: sandbox calls = %q, want no sandbox", earlier, calls)
			}
			if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusFailed {
				t.Fatalf("%s left behind: results = %+v, want the task failed", earlier, h.api.results)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "上一个 7 号任务留下的" {
				t.Fatalf("%s left by the earlier task = %q, %v, want it untouched", earlier, data, err)
			}
		})
	}
}

func TestEveryTargetGetsItsOwnBareRepositoryInsideTheDataDirectory(t *testing.T) {
	r := New(Config{DataDir: "/data"}, nil, nil, nil, nil)
	targets := []string{
		"", "ZefiroBot", "a", "a.git", "scratch", "remotes", "repos",
		"https://a.git/x", "https://h.com/a", "https://h.com/a.git", "https://h.com/a.git/b", "https://h.com/a/b", "https://h.com/a_b",
		"https://github.com/DiheMoe/ZerinoBot",
	}
	seen := map[string]string{}
	for _, target := range targets {
		repo := r.bareRepo(target)
		if other, taken := seen[repo]; taken {
			t.Errorf("targets %q and %q share the repository %s", target, other, repo)
		}
		seen[repo] = target
		if rel, err := filepath.Rel("/data", repo); err != nil || strings.HasPrefix(rel, "..") || strings.Count(rel, "/") > 1 {
			t.Errorf("repository of %q = %s, want it at most two levels below the data directory", target, repo)
		}
	}
	for repo, target := range seen {
		for other := range seen {
			if other != repo && strings.HasPrefix(other, repo+"/") {
				t.Errorf("repository %s of %q lies inside %s of %q", other, seen[other], repo, target)
			}
		}
	}
	if got, want := r.bareRepo("https://github.com/DiheMoe/ZerinoBot"), "/data/remotes/github.com+DiheMoe+ZerinoBot.git"; got != want {
		t.Errorf("repository of an https target = %s, want %s", got, want)
	}
}

func TestAnOutputDirectoryWithASubdirectoryTheAgentLockedIsStillRemoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("做完了"))
		sandbox.awaitStdinClosed(t)
		locked := filepath.Join(h.out(7), "locked")
		if err := os.MkdirAll(filepath.Join(locked, "inside"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		sandbox.end(Finished)
		h.wait()

		if _, err := os.Lstat(h.out(7)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("output directory after the task: %v, want it removed", err)
		}
	})
}

func TestATaskWhoseTargetCouldReachOutsideTheDataDirectoryFailsBeforeASandboxIsCreated(t *testing.T) {
	for _, task := range []api.Task{
		{ID: 7, Target: "../escape", Base: "task/1", Text: "接着做"},
		{ID: 7, Target: "https://github.com/a/../../b", Text: "克隆一下"},
	} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			if err := os.MkdirAll(filepath.Join(h.data, "escape.git"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.data, "escape.git", "HEAD"), []byte("ref: refs/heads/master\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			h.run(t.Context(), task)
			h.wait()

			if calls := h.api.journal.sandbox(); len(calls) != 0 {
				t.Fatalf("target %q: sandbox calls = %q, want none", task.Target, calls)
			}
			if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusFailed {
				t.Fatalf("target %q: results = %+v, want the task failed", task.Target, h.api.results)
			}
		})
	}
}

func TestTheEndOfStderrNeverHoldsPartOfTheToken(t *testing.T) {
	noise := strings.Repeat("令牌 "+agentToken+"\n", 1000)
	for _, size := range []int{7, 1000, len(noise)} {
		last := tail{redact: fakeAgent{}.Redact}
		for chunk := range slices.Chunk([]byte(noise), size) {
			last.add(chunk)
		}
		if kept := last.String(); strings.Contains(kept, agentToken[len(agentToken)-6:]) || strings.Contains(kept, agentToken[:6]) || len(kept) < stderrTail/2 {
			t.Errorf("kept %d bytes after chunks of %d, starting with %q, want most of the last %d bytes without any part of the token", len(kept), size, kept[:60], stderrTail)
		}
	}
}

func TestATaskWithAWebsiteSucceedsOnlyWhenItIsPublished(t *testing.T) {
	gateway := errors.New("bad gateway")
	for _, tt := range []struct {
		name      string
		prepare   func(*fakeAPI)
		ending    Ending
		status    string
		detail    string
		published int
	}{
		{"published after the main program restarted", func(a *fakeAPI) { a.siteErrs = []error{gateway, gateway} }, Finished, api.StatusSucceeded, "", 1},
		{"refused for a reason the user has to know", func(a *fakeAPI) { a.siteFailure = "key 无效" }, Finished, api.StatusFailed, "key 无效", 1},
		{"the main program never answers", func(a *fakeAPI) { a.siteErrs = slices.Repeat([]error{gateway}, 1000) }, Finished, api.StatusFailed, "多次重试后仍未成功", 0},
		{"the coding agent failed", func(*fakeAPI) {}, AgentFailed, api.StatusFailed, "", 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			sandbox := h.start(t.Context(), api.Task{ID: 7, Text: "做一个网页"})
			sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("做完了"))
			sandbox.awaitStdinClosed(t)
			sandbox.commits, sandbox.site, sandbox.source = &Commits{Titles: []string{"feat: 网页"}}, []byte("site"), []byte("source")
			h.api.set(tt.prepare)
			sandbox.end(tt.ending)
			h.wait()

			if len(h.api.results) != 1 {
				t.Fatalf("%s: results = %+v, want one", tt.name, h.api.results)
			}
			result, detail := h.api.results[0], ""
			for _, f := range result.Failures {
				if f.Kind == api.FailureNotPublished {
					detail = f.Detail
				}
			}
			if result.Status != tt.status || detail != tt.detail || result.Branch != "task/7" || h.api.published != tt.published {
				t.Errorf("%s: result = %+v, published %d times", tt.name, result, h.api.published)
			}
		})
	}
}

func TestOnlyATaskWithoutARepositoryHandsInItsSourceWithItsWebsite(t *testing.T) {
	for target, want := range map[string]string{"": "source", "ZefiroBot": ""} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			sandbox := h.start(t.Context(), api.Task{ID: 7, Target: target, Text: "做一个网页"})
			sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("做完了"))
			sandbox.awaitStdinClosed(t)
			sandbox.site, sandbox.source = []byte("site"), []byte("source")
			sandbox.end(Finished)
			h.wait()

			if got := string(h.api.website.Source); h.api.published != 1 || got != want {
				t.Errorf("target %q: published %d times with source %q, want once with %q", target, h.api.published, got, want)
			}
		})
	}
}

func TestAFileThatCannotBeDeliveredFailsTheTaskWithoutHoldingBackTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("做完了"))
		sandbox.awaitStdinClosed(t)
		sandbox.files = map[string][]byte{"a.zip": nil, "b.zip": []byte("b")}
		sandbox.end(Finished)
		h.wait()

		want := []api.Failure{{Kind: api.FailureNotDelivered, Detail: "a.zip：读不出来"}}
		if len(h.api.results) != 1 || h.api.results[0].Status != api.StatusFailed || !reflect.DeepEqual(h.api.results[0].Failures, want) {
			t.Errorf("results = %+v, want the task failed with %+v", h.api.results, want)
		}
		if !reflect.DeepEqual(h.api.files, []string{"b.zip"}) {
			t.Errorf("delivered = %q, want the other file", h.api.files)
		}
	})
}
