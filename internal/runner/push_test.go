package runner

import (
	"path/filepath"
	"reflect"
	"testing"

	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

func TestABranchIsPushedOnlyToTheHostTheLoginIsFor(t *testing.T) {
	const repo = "https://code.example/a/b"
	const fork = "https://code.example/me/b"
	for _, c := range []struct{ origin, fork, want string }{
		{"https://code.example/a/b", "", repo},
		{"https://me:secret@code.example/a/b.git", "", repo},
		{"git@code.example:a/b.git", "", repo},
		{"ssh://git@code.example:22/a/b.git", "", repo},
		{"https://code.example.evil/a/b", "", ""},
		{"/home/me/b.git", "", ""},
		{repo, fork, fork},
		{repo, "https://code.example.evil/me/b", ""},
	} {
		h := newHarness(t)
		h.sandboxes.origin = c.origin
		h.api.pushes = []api.Push{{ID: 3, TaskID: 7, Target: "ZefiroBot", Repo: c.fork, Branch: "feat/command", Host: "code.example", Username: "bot", Password: "code-key"}}

		h.runner.pushRequested(t.Context())

		if len(h.api.pushed) != 1 {
			t.Fatalf("%+v: results = %+v, want one", c, h.api.pushed)
		}
		result := h.api.pushed[0]
		if c.want == "" {
			if result.Failure == "" || len(h.sandboxes.pushed) != 0 {
				t.Errorf("%+v: result = %+v and pushes %+v, want a refusal", c, result, h.sandboxes.pushed)
			}
			continue
		}
		spec := []PushSpec{{Repo: filepath.Join(h.data, "repos", "ZefiroBot.git"), Branch: "task/7", Address: c.want, RemoteBranch: "feat/command", Username: "bot", Password: "code-key"}}
		if result != (api.PushResult{Repo: c.want, DefaultBranch: "main"}) || !reflect.DeepEqual(h.sandboxes.pushed, spec) {
			t.Errorf("%+v: result = %+v and pushes %+v, want %+v", c, result, h.sandboxes.pushed, spec)
		}
	}
}
