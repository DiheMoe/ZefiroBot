package bwrap

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/runner"
	"github.com/DiheMoe/ZefiroBot/internal/runner/claude"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const fakeToken = "sk-ant-oat01-not-a-real-token-0123456789"

func codingAgent() *claude.CodingAgent {
	agent, err := claude.New(claude.Config{Token: fakeToken, Effort: "high"})
	if err != nil {
		panic(err)
	}
	return agent
}

type mainProgram struct {
	mu       sync.Mutex
	task     *api.Task
	message  *api.Message
	events   []api.Event
	answers  map[int64]string
	website  api.WebsiteRequest
	files    map[string]string
	finished chan api.ResultRequest
}

func (m *mainProgram) Register(context.Context, string, api.RegisterRequest) error { return nil }

func (m *mainProgram) Claim(context.Context, api.LeaseRequest) (*api.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task := m.task
	m.task = nil
	return task, nil
}

func (m *mainProgram) Renew(context.Context, string) (api.Renewal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.message == nil {
		return api.Renewal{}, nil
	}
	if _, answered := m.answers[m.message.ID]; answered {
		return api.Renewal{}, nil
	}
	return api.Renewal{Messages: []api.Message{*m.message}}, nil
}

func (m *mainProgram) Report(_ context.Context, _ int64, events []api.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, events...)
	return nil
}

func (m *mainProgram) Ask(context.Context, int64, string) error { return nil }

func (m *mainProgram) Answer(_ context.Context, _, messageID int64, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.answers[messageID] = text
	return nil
}

func (m *mainProgram) PublishWebsite(_ context.Context, _ int64, req api.WebsiteRequest) (string, error) {
	m.website = req
	return "", nil
}

func (m *mainProgram) DeliverFile(_ context.Context, _ int64, name string, data []byte) (string, error) {
	m.files[name] = string(data)
	return "", nil
}

func (m *mainProgram) Finish(_ context.Context, _ int64, result api.ResultRequest) error {
	m.finished <- result
	return nil
}

func (m *mainProgram) Pushes(context.Context, string) ([]api.Push, error) { return nil, nil }

func (m *mainProgram) Pushed(context.Context, int64, api.PushResult) error { return nil }

func (m *mainProgram) said(text string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.events {
		if e.Type == api.EventSaid && e.Text == text {
			return true
		}
	}
	return false
}

type testRunner struct {
	t       *testing.T
	main    *mainProgram
	data    string
	stopped chan error
}

func git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.invalid"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func startRunner(t *testing.T, task api.Task, message *api.Message, before func(data string)) *testRunner {
	t.Helper()
	dir := t.TempDir()
	repo, library, data := filepath.Join(dir, "demo"), filepath.Join(dir, "library"), filepath.Join(dir, "data")
	if err := os.Mkdir(data, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, "init", "--quiet", "--initial-branch", "master", repo)
	git(t, "-C", repo, "commit", "--quiet", "--allow-empty", "-m", "chore: 起点")
	git(t, "-C", repo, "update-ref", "refs/remotes/origin/master", "HEAD")
	git(t, "-C", repo, "commit", "--quiet", "--allow-empty", "-m", "feat: 还没推送的改动")
	git(t, "init", "--quiet", "--initial-branch", "main", library)
	git(t, "-C", library, "commit", "--quiet", "--allow-empty", "-m", "chore: 库的起点")
	git(t, "-C", library, "switch", "--quiet", "--create", "feat/x")
	git(t, "-C", library, "commit", "--quiet", "--allow-empty", "-m", "feat: 还没合并的改动")
	if before != nil {
		before(data)
	}

	task.Author = api.Author{Name: "-小明 $HOME", Email: "me@example.com"}
	f := &testRunner{t: t, data: data, stopped: make(chan error, 1)}
	f.main = &mainProgram{task: &task, message: message, answers: map[int64]string{}, files: map[string]string{}, finished: make(chan api.ResultRequest, 1)}
	ctx, stop := context.WithCancel(context.Background())
	r := runner.New(runner.Config{
		ID:          "test",
		Version:     "test",
		Repos:       map[string]string{"demo": filepath.Join(repo, ".git"), "library": filepath.Join(library, ".git")},
		DataDir:     data,
		Concurrency: 1,
		IdleTimeout: time.Minute,
		MaxDuration: 2 * time.Minute,
	}, f.main, codingAgent(), sandboxes, slog.New(slog.DiscardHandler))
	go func() { f.stopped <- r.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-f.stopped; err != nil {
			t.Errorf("Run = %v", err)
		}
	})
	return f
}

func (f *testRunner) result() api.ResultRequest {
	f.t.Helper()
	select {
	case result := <-f.main.finished:
		return result
	case <-time.After(90 * time.Second):
		f.t.Fatal("the task did not finish within 90 seconds")
		return api.ResultRequest{}
	}
}

func (f *testRunner) noSandboxesLeft() {
	f.t.Helper()
	groups, err := filepath.Glob(filepath.Join(cgroupRoot, "*-*"))
	dirs, dirErr := os.ReadDir(sandboxes.cfg.Dir)
	if err != nil || dirErr != nil || len(groups) != 0 || len(dirs) != 0 {
		f.t.Fatalf("left behind: cgroups %v, %v and directories %v, %v, want none", groups, err, dirs, dirErr)
	}
}

func TestATaskRunsInARealSandboxFromItsClaimToTheBranchInTheBareRepository(t *testing.T) {
	task := api.Task{ID: 7, Target: "demo", Text: "加一个文件"}
	f := startRunner(t, task, &api.Message{ID: 5, Text: "换个做法", Urgent: true, Source: api.SourceRelay}, nil)
	result := f.result()
	f.noSandboxesLeft()

	relayed := strings.TrimSuffix(string(codingAgent().Line("[超级用户通过机器人发来的消息]\n换个做法", true)), "\n")
	want := api.ResultRequest{
		Status:       api.StatusSucceeded,
		Branch:       "task/7",
		Commits:      []string{"feat: 假的提交"},
		DiffStat:     api.DiffStat{Files: 1, Added: 1},
		PatchPath:    "tasks/7/uncommitted.patch",
		CostMicroUSD: 250000,
		Turns:        3,
	}
	if prompt, rest, _ := strings.Cut(result.Report, "\n"); !strings.Contains(prompt, "加一个文件") || rest != relayed {
		t.Fatalf("the fake Claude Code received %q, want the text of the task on one line and then %q", result.Report, relayed)
	}
	result.Report, result.DurationMS = "", 0
	if !reflect.DeepEqual(result, want) {
		t.Fatalf("result = %+v\nwant %+v", result, want)
	}

	f.main.mu.Lock()
	reported, err := json.Marshal(f.main.events)
	answers := f.main.answers
	f.main.mu.Unlock()
	if err != nil || strings.Contains(string(reported), fakeToken) || strings.Contains(string(reported), "工具的输出") {
		t.Fatalf("progress = %s, want neither the token nor any tool output", reported)
	}
	if !f.main.said("环境里的令牌是 [已隐藏]") || !strings.Contains(string(reported), `"tool":"Bash"`) {
		t.Fatalf("progress = %s, want the tool call and what the coding agent said, with the token hidden", reported)
	}
	if !reflect.DeepEqual(answers, map[int64]string{5: "带话收到了"}) {
		t.Fatalf("answers = %v, want the first words after the relayed message", answers)
	}

	workspace := filepath.Join(f.data, "tasks", "7", "workspace")
	if log := git(t, "-C", filepath.Join(workspace, "references", "library"), "log", "--format=%s"); log != "chore: 库的起点" {
		t.Fatalf("the other registered repository in the workspace is at %q, want its main branch", log)
	}
	bare := filepath.Join(f.data, "repos", "demo.git")
	if log := git(t, "--git-dir", bare, "log", "--format=%an %s", "task/7"); log != "-小明 $HOME feat: 假的提交\ntest chore: 起点" {
		t.Fatalf("history of task/7 in the bare repository = %q, want the commit of the task by its author on top of the starting point", log)
	}
	if patch, err := os.ReadFile(filepath.Join(f.data, "tasks", "7", "uncommitted.patch")); err != nil || !strings.Contains(string(patch), "draft.txt") {
		t.Fatalf("saved patch = %q, %v, want the uncommitted file in it", patch, err)
	}
}

func zipped(t *testing.T, data []byte) []string {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, file := range r.File {
		if !file.Mode().IsDir() {
			files = append(files, file.Name)
		}
	}
	slices.Sort(files)
	return files
}

func TestATaskHandsInItsWebsiteItsFilesAndItsSource(t *testing.T) {
	f := startRunner(t, api.Task{ID: 8, Text: "做一个网页"}, nil, nil)
	if result := f.result(); result.Status != api.StatusSucceeded || result.Branch != "task/8" {
		t.Fatalf("result = %+v, want the task to succeed with its branch stored", result)
	}
	if site := zipped(t, f.main.website.Site); !slices.Equal(site, []string{"assets/app.js", "index.html"}) {
		t.Errorf("site has %q", site)
	}
	if source := zipped(t, f.main.website.Source); !slices.Equal(source, []string{"src/app.js"}) {
		t.Errorf("source has %q", source)
	}
	if want := map[string]string{"app.bin": "program\n"}; !maps.Equal(f.main.files, want) {
		t.Errorf("files = %q, want %q", f.main.files, want)
	}
}

func TestATaskCanDeliverWhatTheTaskBeforeItBuiltButNotChangeIt(t *testing.T) {
	var before string
	f := startRunner(t, api.Task{ID: 9, Target: "demo", Text: "部署做好的网页", Previous: &api.PreviousTask{ID: 8}}, nil, func(data string) {
		before = filepath.Join(data, "tasks", "8", "workspace", "site")
		if err := os.MkdirAll(before, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(before, "index.html"), []byte("page"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if result := f.result(); result.Status != api.StatusSucceeded || result.Branch != "" {
		t.Fatalf("result = %+v, want the task to succeed without a commit", result)
	}
	if site := zipped(t, f.main.website.Site); !slices.Equal(site, []string{"index.html"}) {
		t.Errorf("site has %q, want what the task before it built", site)
	}
	if left, err := os.ReadDir(before); err != nil || len(left) != 1 {
		t.Errorf("the workspace of the task before it has %v, %v, want it untouched", left, err)
	}
}

func TestATaskNumberUsedAgainLeavesTheEarlierBranchInTheBareRepositoryAsItWas(t *testing.T) {
	task := api.Task{ID: 7, Target: "demo", Text: "加一个文件"}
	var bare, earlier string
	f := startRunner(t, task, &api.Message{ID: 5, Text: "换个做法", Source: api.SourceRelay}, func(data string) {
		bare = filepath.Join(data, "repos", "demo.git")
		git(t, "init", "--quiet", "--bare", bare)
		earlier = git(t, "--git-dir", bare, "commit-tree", git(t, "--git-dir", bare, "mktree"), "-m", "feat: 上一个 7 号任务的提交")
		git(t, "--git-dir", bare, "update-ref", "refs/heads/task/7", earlier)
	})
	result := f.result()
	f.noSandboxesLeft()

	if result.Status != api.StatusFailed || result.Branch != "" || !slices.Equal(result.Failures, []api.Failure{{Kind: api.FailureCommitsNotStored, Path: "tasks/7/out"}}) {
		t.Fatalf("result = %+v, want the task failed because its commits could not be stored", result)
	}
	if got := git(t, "--git-dir", bare, "rev-parse", "task/7"); got != earlier {
		t.Fatalf("task/7 in the bare repository = %s, want the earlier task's commit %s", got, earlier)
	}
	if _, err := os.Stat(filepath.Join(f.data, "tasks", "7", "out", "result.bundle")); err != nil {
		t.Fatalf("bundle in the output directory: %v, want it kept", err)
	}
}

func TestABundleWithAHostileTreeIsNotStoredInTheBareRepository(t *testing.T) {
	task := api.Task{ID: 8, Target: "demo", Text: "在树里藏一个 .git"}
	f := startRunner(t, task, nil, nil)
	result := f.result()
	f.noSandboxesLeft()

	if result.Status != api.StatusFailed || result.Branch != "" {
		t.Fatalf("result = %+v, want the task failed without a branch", result)
	}
	bare := filepath.Join(f.data, "repos", "demo.git")
	if out, err := exec.Command("git", "--git-dir", bare, "rev-parse", "--verify", "--quiet", "refs/heads/task/8").CombinedOutput(); err == nil {
		t.Fatalf("the bare repository has task/8 at %s, want the bundle refused by the object check", out)
	}
}

func TestATaskWhoseCommitsCannotBePackedFailsAndSaysTheyMayBeLost(t *testing.T) {
	for id, text := range map[int64]string{10: "提交以后弄坏仓库", 11: "提交以后改掉分支名"} {
		t.Run(text, func(t *testing.T) {
			f := startRunner(t, api.Task{ID: id, Target: "demo", Text: text}, nil, nil)
			result := f.result()
			f.noSandboxesLeft()

			if result.Status != api.StatusFailed || result.Branch != "" || !slices.Contains(result.Failures, api.Failure{Kind: api.FailureMayBeIncomplete}) {
				t.Fatalf("result = %+v, want the task failed and its commits said to be possibly lost", result)
			}
		})
	}
}
