package task

import (
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
)

type fakeCodeHost struct{ port.CodeHost }

func (fakeCodeHost) GitLogin(key string) port.GitLogin {
	return port.GitLogin{Host: "code.example", Username: "bot", Password: key}
}

func TestTheKeyIsGivenOutOnlyWhileABranchWaitsToBePushedAndTheResultReachesWhoeverAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const repo = "https://code.example/a/b"
		ctx, store := t.Context(), &fakeStore{
			tasks:   []rules.Task{{ID: 1, Target: repo, Status: rules.Succeeded, Result: rules.Result{Branch: "task/1"}}},
			runners: []rules.Runner{{ID: "runner", SeenAt: time.Now()}},
		}
		s := New(Deps{Tasks: store, RunnerTasks: store, ToolKeys: fakeKeys{}, CodeHosts: map[string]port.CodeHost{"host": fakeCodeHost{}}, SuperUsers: []string{superUser.ID}, Logger: slog.New(slog.DiscardHandler)})
		waiting := func() []WaitingPush {
			t.Helper()
			got, err := s.WaitingPushes(ctx, "runner")
			if err != nil {
				t.Fatal(err)
			}
			return got
		}

		for asked, want := range map[string]string{"": "task/1", "feat/command": "feat/command"} {
			answers := make(chan rules.Push, 1)
			go func() {
				p, err := asSuperUser(t, s).PushBranch(ctx, 1, "", asked)
				if err != nil {
					t.Error(err)
				}
				answers <- p
			}()
			synctest.Wait()
			got := waiting()
			if len(got) != 1 || got[0].TaskID != 1 || got[0].Branch != want || got[0].Login.Password != "code-key" {
				t.Fatalf("waiting = %+v after asking for the branch %q, want %q with the key", got, asked, want)
			}
			if err := s.Pushed(ctx, got[0].ID, repo, "main", ""); err != nil {
				t.Fatal(err)
			}
			if p := <-answers; p.Repo != repo || p.DefaultBranch != "main" || p.Failure != "" {
				t.Fatalf("answer = %+v, want the repository and its default branch", p)
			}
			if got := waiting(); len(got) != 0 {
				t.Fatalf("waiting = %+v after the result", got)
			}
		}

		if p, err := asSuperUser(t, s).PushBranch(ctx, 1, "", ""); err != nil || !p.FinishedAt.IsZero() || len(waiting()) != 1 {
			t.Fatalf("PushBranch = %+v, %v, want it to stop waiting while the push stays offered", p, err)
		}
		time.Sleep(rules.PushWindow)
		if got := waiting(); len(got) != 0 {
			t.Fatalf("waiting = %+v long after it was asked for", got)
		}
	})
}
