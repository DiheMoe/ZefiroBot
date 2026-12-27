package runner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestAWorkspaceIsKeptWhileItsTaskRunsAndForSevenDaysAfterwardsAndUnsavedWorkForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		sandbox := h.start(t.Context(), develop)
		dir := h.runner.taskDir(develop.ID)
		file := filepath.Join(dir, "workspace", "repo", "locked", "draft.txt")
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, nil, 0o644), os.Chmod(filepath.Dir(file), 0)); err != nil {
			t.Fatal(err)
		}
		sweptTo := func(when string, want bool) {
			t.Helper()
			h.runner.sweep(t.Context())
			if _, err := os.Stat(filepath.Join(dir, "workspace")); (err == nil) != want {
				t.Fatalf("workspace %s: %v, want it there = %v", when, err, want)
			}
		}

		old := time.Now().Add(-2 * workDirRetention)
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
		sweptTo("of a task that has been running for two weeks", true)

		sandbox.patchErr = errors.New("磁盘满了")
		sandbox.emit(inputRead(inputText(t, sandbox.nextInput(t))), turnEnded("做完了"))
		sandbox.awaitStdinClosed(t)
		sandbox.end(Finished)
		h.wait()
		time.Sleep(workDirRetention - time.Minute)
		sweptTo("just under seven days after the task ended", true)
		time.Sleep(2 * time.Minute)
		sweptTo("just over seven days after the task ended", false)
		if _, err := os.Stat(h.out(develop.ID)); err != nil {
			t.Fatalf("output directory with the patch that was not saved: %v, want it kept", err)
		}
	})
}
