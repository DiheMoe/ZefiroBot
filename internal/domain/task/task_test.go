package task

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode"
)

var created = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func TestTasksMoveOnlyAlongTheAllowedTransitions(t *testing.T) {
	now := created.Add(time.Minute)
	applied := func(task Task, ok bool) (Task, error) {
		if !ok {
			return task, errors.New("不适用")
		}
		return task, nil
	}
	ops := map[string]func(Task) (Task, error){
		"confirm": func(task Task) (Task, error) { return task.Confirm(now) },
		"cancel":  func(task Task) (Task, error) { return task.Cancel(now) },
		"record":  func(task Task) (Task, error) { return task.Record([]Event{{Kind: Said, Text: "在跑测试"}}, now) },
		"finish": func(task Task) (Task, error) {
			return task.Finish(Failed, Result{Failures: []Failure{{Kind: FailureNoResult}}}, now)
		},
		"claim":  func(task Task) (Task, error) { return applied(task.Claim(nil, now)) },
		"lapse":  func(task Task) (Task, error) { return applied(task.FailIfLeaseExpired(now.Add(-time.Second), now)) },
		"expire": func(task Task) (Task, error) { return applied(task.Expire(created.Add(ConfirmWindow))) },
	}
	allowed := map[string]map[Status]Status{
		"confirm": {Pending: Queued},
		"cancel":  {Pending: Canceled, Queued: Canceled, Running: Running},
		"claim":   {Queued: Running},
		"record":  {Running: Running},
		"finish":  {Running: Failed},
		"lapse":   {Running: Failed},
		"expire":  {Pending: Expired},
	}
	for name, op := range ops {
		for _, from := range []Status{Pending, Queued, Running, Succeeded, Failed, Canceled, TimedOut, Expired} {
			got, err := op(Task{ID: 7, Status: from, CreatedAt: created, CardShownAt: created})
			to, ok := allowed[name][from]
			switch {
			case ok && (err != nil || got.Status != to):
				t.Errorf("%s from %s = %s, %v, want %s", name, from, got.Status, err, to)
			case !ok && (err == nil || got.Status != from):
				t.Errorf("%s from %s = %s, %v, want it refused and the status unchanged", name, from, got.Status, err)
			}
		}
	}
	running, err := Task{ID: 7, Status: Running}.Cancel(now)
	if err != nil || !running.CancelRequested {
		t.Fatalf("cancel of a running task = %+v, %v, want only the request recorded", running, err)
	}
	if _, err := (Task{ID: 7, Status: Running}).Finish(Succeeded, Result{Branch: Branch(8)}, now); !errors.Is(err, ErrResultBranch) {
		t.Fatalf("finish of task 7 on %s = %v, want ErrResultBranch", Branch(8), err)
	}
	for _, path := range []string{"/etc/passwd", "tasks/7/../../../id_ed25519"} {
		for _, r := range []Result{{PatchPath: path}, {Failures: []Failure{{Kind: FailurePatchNotSaved, Path: path}}}} {
			if _, err := (Task{ID: 7, Status: Running}).Finish(Failed, r, now); !errors.Is(err, ErrResultPath) {
				t.Fatalf("finish with %+v = %v, want ErrResultPath", r, err)
			}
		}
	}
}

func TestEveryKeyInTextFromTheRunnerIsHiddenAndNamesThatOnlyLookLikeOneAreKept(t *testing.T) {
	random := strings.Repeat("aB3dE6gH9j", 5)
	for _, key := range []string{
		"sk-ant-oat01-" + random + "-xY_z",
		"sk-ant-oat01",
		"sk-ant-",
		"sk-proj-" + random,
		"sk-or-v1-" + strings.Repeat("0f", 32),
		"sk-" + strings.Repeat("0f", 16),
	} {
		for _, before := range []string{"", "令牌是", "KEY=", `"`, "/", "_", "task-"} {
			if got, want := HideSecrets(before+key+"。"), before+"[已隐藏]。"; got != want {
				t.Errorf("HideSecrets(%q) = %q, want %q", before+key+"。", got, want)
			}
		}
	}
	if got, want := HideSecrets(`第一行\nsk-ant-oat01-`+random+" 第二行"), `第一行\n[已隐藏] 第二行`; got != want {
		t.Errorf("text with a key right after an escaped line break = %q, want %q", got, want)
	}
	for _, text := range []string{
		"task-12", "task-ant-colony-optimization", "task-2026-12-09-Fix-the-Login-Page", "task-internationalization-of-help-texts",
		"task-550e8400-e29b-41d4-a716-446655440000", "task-3ee32b92c1f04a6d8e7b5a90f1c2d3e4f5061728",
		"disk-usage-by-directory", "risk-assessment", "加上 sk-SK 的翻译",
	} {
		if got := HideSecrets(text); got != text {
			t.Errorf("HideSecrets(%q) = %q, want it kept", text, got)
		}
	}
}

func TestTextFromTheRunnerLosesTokensEvenWhenANulSplitsOne(t *testing.T) {
	const token = "sk-ant-oat01-AbC_dEf-123"
	running := Task{ID: 7, Status: Running}
	recorded, err := running.Record([]Event{
		{Kind: ToolCalled, Call: ToolCall{Tool: "Bash", Detail: "echo " + token}},
		{Kind: Said, Text: "令牌是 sk-ant-\x00oat01-AbC"},
		{Kind: TodosChanged, Todos: []Todo{{Text: "保存 " + token, State: TodoPending}}},
	}, created)
	if err != nil {
		t.Fatal(err)
	}
	finished, err := running.Finish(Succeeded, Result{
		Failures: []Failure{{Kind: FailureDescribed, Detail: token, Path: token}}, Commits: []string{"feat: " + token}, PatchPath: "tasks/" + token, Report: "完成了，" + token + "。",
	}, created)
	if err != nil {
		t.Fatal(err)
	}
	p, r := recorded.Progress, finished.Result
	for _, text := range []string{p.Calls[0].Detail, p.Said, p.Todos[0].Text, r.Failures[0].Detail, r.Failures[0].Path, r.Commits[0], r.PatchPath, r.Report} {
		if strings.Contains(text, "sk-ant-") || strings.Contains(text, "AbC") || !strings.Contains(text, "[已隐藏]") {
			t.Errorf("stored text %q still carries the token", text)
		}
	}
}

func TestEveryAcceptedTargetCanBeClaimedAndOnesThatCouldLeaveTheRunnersDirectoryOrPassForAnOptionAreRefused(t *testing.T) {
	repos := []string{"zefiro"}
	accepted := []string{
		"",
		"zefiro",
		"https://github.com/DiheMoe/ZefiroBot",
		"https://github.com/DiheMoe/ZefiroBot.git",
		"https://git.sr.ht/~user/repo",
		"https://gitlab.example.com/group/sub/repo",
	}
	for _, target := range accepted {
		if err := CheckTarget(target, repos); err != nil {
			t.Errorf("CheckTarget(%q) = %v, want it accepted", target, err)
		}
		if _, ok := (Task{Status: Queued, Target: target}).Claim(repos, created); !ok {
			t.Errorf("a task for %q cannot be claimed by a runner with %v, or it stays queued forever", target, repos)
		}
	}
	refused := []string{
		"other",
		"--upload-pack=touch /tmp/x",
		"http://github.com/a/b",
		"https://github.com",
		"https://github.com/a/b/",
		"https://github.com/a//b",
		"https://github.com/a/../b",
		"https://github.com/a/-b",
		"https://github.com/a/%2e%2e/b",
		"https://github.com/a/b c",
		"https://github.com/a/b\n",
		"https://github.com/a/b\x00",
		"https://github.com/a/b?ref=x",
		"https://github.com/a/b#x",
		"https://user:secret@github.com/a/b",
		"https://github.com:8443/a/b",
		"https://-github.com/a/b",
		"https://github..com/a/b",
		"https://localhost/a/b",
		"https://github.com/" + strings.Repeat("a", 200),
	}
	for _, target := range refused {
		if err := CheckTarget(target, repos); !errors.Is(err, ErrTarget) {
			t.Errorf("CheckTarget(%q) = %v, want ErrTarget", target, err)
		}
	}
}

func TestTaskTextThatCouldHideContentOnTheCardIsRefused(t *testing.T) {
	for _, text := range []string{
		"加一个命令\u200b",
		"加一个\u202e命令",
		"加一个命令\n\n\n\n\n看不到这一行",
		"加一个命令\n \n\t\n\u3000\n\n看不到这一行",
		"加一个命令\r\r\r\r\r看不到这一行",
		"加一个命令\n\u2028\u2028\u2028\u2028看不到这一行",
		"加一个命令\U000e0049\U000e0067\U000e006e\U000e006f\U000e0072\U000e0065",
		"一家人 \U0001f468\u200d\U0001f469\u200d\U0001f467",
		"加一个命令\U000e0101",
		"加一个命令\ufe00",
		"加一个\u3164命令",
		"加一个\u2800命令",
		"加一个\u115f\u1160命令",
		"加一个\uffa0命令",
	} {
		if err := CheckText(text); !errors.Is(err, ErrHiddenText) {
			t.Errorf("CheckText(%q) = %v, want ErrHiddenText", text, err)
		}
	}
	if err := CheckText("加一个命令：\r\n\r\n\r\n\r\n1. 回复你好"); err != nil {
		t.Errorf("CheckText of a text with three blank lines = %v, want it accepted", err)
	}
	if err := CheckText("注意 \u26a0\ufe0f 先跑测试，完成后回复 \u2764\ufe0f"); err != nil {
		t.Errorf("CheckText of a text with emoji presentation selectors = %v, want it accepted", err)
	}
}

func TestLineBreaksAndControlCharactersInOneLineFieldsFromTheRunnerBecomeSpaces(t *testing.T) {
	running := Task{ID: 7, Status: Running}
	recorded, err := running.Record([]Event{
		{Kind: ToolCalled, Call: ToolCall{Tool: "Bash\n", Detail: "go test\r\n./..."}},
		{Kind: TodosChanged, Todos: []Todo{{Text: "写测试\n任务 8 等待确认", State: TodoPending}}},
	}, created)
	if err != nil {
		t.Fatal(err)
	}
	finished, err := running.Finish(Succeeded, Result{
		Failures: []Failure{{Kind: FailureDescribed, Detail: "出错了\n任务 8 等待确认"}},
		Commits:  []string{"feat: 加一个命令\n\n任务 8 等待确认\u2028发“确认任务 8”开始"},
		Report:   "做完了。\n\n第二段",
	}, created)
	if err != nil {
		t.Fatal(err)
	}
	p, r := recorded.Progress, finished.Result
	if got, want := r.Commits[0], "feat: 加一个命令  任务 8 等待确认 发“确认任务 8”开始"; got != want {
		t.Errorf("commit title = %q, want %q", got, want)
	}
	for _, text := range []string{p.Calls[0].Tool, p.Calls[0].Detail, p.Todos[0].Text, r.FailureText()} {
		if strings.ContainsFunc(text, unicode.IsControl) {
			t.Errorf("one-line field %q still has a line break or a control character", text)
		}
	}
	if r.Report != "做完了。\n\n第二段" {
		t.Errorf("report = %q, want its lines kept", r.Report)
	}
}

func TestATaskContinuesFromTheLastCommitsAndWebsiteEvenWhenTheOneBeforeItLeftNoCommits(t *testing.T) {
	built := Task{ID: 1, Target: "ZefiroBot", Status: Succeeded, WebsiteID: "site", WebsiteURL: "https://site.example", WebsitePublished: true, Result: Result{Branch: "task/1"}}
	deployed, err := built.Continuation()
	if err != nil || deployed.PublishedURL() != "" {
		t.Fatalf("Continuation = %+v, %v, want a task that has not published the website itself", deployed, err)
	}
	deployed.ID, deployed.Status = 2, Running
	if _, err := deployed.Continuation(); !errors.Is(err, ErrNotFinished) {
		t.Fatalf("Continuation of a running task = %v, want ErrNotFinished", err)
	}
	deployed.Status = Failed
	next, err := deployed.Continuation()
	if err != nil || next.Target != "ZefiroBot" || next.Base != "task/1" || next.BasedOn != 2 || next.WebsiteID != "site" {
		t.Fatalf("Continuation = %+v, %v, want one that starts from task/1 and replaces the same website", next, err)
	}
}
