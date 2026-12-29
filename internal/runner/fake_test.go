package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const leaseID = "LEASE0123456789ABCDEF"

type journal struct {
	mu      sync.Mutex
	entries []string
}

func (j *journal) add(format string, args ...any) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = append(j.entries, fmt.Sprintf(format, args...))
}

func (j *journal) all() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.entries)
}

func (j *journal) sandbox() []string {
	return slices.DeleteFunc(j.all(), func(entry string) bool { return strings.HasPrefix(entry, "api ") })
}

type fakeAPI struct {
	journal *journal

	mu          sync.Mutex
	claims      []claimReply
	claimGate   chan struct{}
	claimed     []api.LeaseRequest
	registered  int
	cancel      bool
	delay       time.Duration
	offered     []api.Message
	renewErr    error
	reportPanic bool
	finishErrs  []error
	siteErrs    []error
	siteFailure string
	published   int
	website     api.WebsiteRequest
	files       []string
	answerErr   error
	answerDelay time.Duration
	askErrs     []error
	askDelay    time.Duration
	renewals    int
	renewed     string
	reports     [][]api.Event
	asks        []string
	answers     []answer
	results     []api.ResultRequest
	pushes      []api.Push
	pushed      []api.PushResult
}

func (a *fakeAPI) set(change func(*fakeAPI)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	change(a)
}

type claimReply struct {
	task *api.Task
	err  error
}

func (a *fakeAPI) Register(context.Context, string, api.RegisterRequest) error {
	a.journal.add("api register")
	a.mu.Lock()
	defer a.mu.Unlock()
	a.registered++
	return nil
}

func (a *fakeAPI) Claim(ctx context.Context, req api.LeaseRequest) (*api.Task, error) {
	a.journal.add("api claim")
	a.mu.Lock()
	a.claimed = append(a.claimed, req)
	var reply claimReply
	if len(a.claims) > 0 {
		reply, a.claims = a.claims[0], a.claims[1:]
	}
	gate := a.claimGate
	a.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return reply.task, reply.err
}

func (a *fakeAPI) Renew(ctx context.Context, leaseID string) (api.Renewal, error) {
	a.journal.add("api renew")
	a.mu.Lock()
	a.renewals++
	a.renewed = leaseID
	renewal := api.Renewal{CancelRequested: a.cancel, Messages: slices.Clone(a.offered)}
	err, delay := a.renewErr, a.delay
	a.mu.Unlock()
	if err := respondAfter(ctx, delay); err != nil {
		return api.Renewal{}, err
	}
	return renewal, err
}

func respondAfter(ctx context.Context, delay time.Duration) error {
	select {
	case <-ctx.Done():
	case <-time.After(delay):
	}
	return ctx.Err()
}

func (a *fakeAPI) Report(ctx context.Context, _ int64, events []api.Event) error {
	a.mu.Lock()
	delay, reportPanic := a.delay, a.reportPanic
	a.mu.Unlock()
	if reportPanic {
		panic("report exploded")
	}
	if err := respondAfter(ctx, delay); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reports = append(a.reports, events)
	return nil
}

func (a *fakeAPI) Ask(ctx context.Context, _ int64, question string) error {
	a.mu.Lock()
	a.asks = append(a.asks, question)
	delay := a.askDelay
	var err error
	if len(a.askErrs) > 0 {
		err, a.askErrs = a.askErrs[0], a.askErrs[1:]
	}
	a.mu.Unlock()
	if err := respondAfter(ctx, delay); err != nil {
		return err
	}
	return err
}

func (a *fakeAPI) Answer(ctx context.Context, _, messageID int64, text string) error {
	a.mu.Lock()
	delay := a.answerDelay
	a.mu.Unlock()
	if err := respondAfter(ctx, delay); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.answerErr != nil {
		return a.answerErr
	}
	a.answers = append(a.answers, answer{messageID: messageID, text: text})
	return nil
}

func (a *fakeAPI) DeliverFile(_ context.Context, _ int64, name string, _ []byte) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.files = append(a.files, name)
	return "", nil
}

func (a *fakeAPI) PublishWebsite(_ context.Context, _ int64, req api.WebsiteRequest) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.siteErrs) > 0 {
		err := a.siteErrs[0]
		a.siteErrs = a.siteErrs[1:]
		return "", err
	}
	a.published++
	a.website = req
	return a.siteFailure, nil
}

func (a *fakeAPI) Finish(ctx context.Context, taskID int64, result api.ResultRequest) error {
	a.journal.add("api finish %d", taskID)
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.finishErrs) > 0 {
		err := a.finishErrs[0]
		a.finishErrs = a.finishErrs[1:]
		return err
	}
	a.results = append(a.results, result)
	return nil
}

func (a *fakeAPI) Pushes(context.Context, string) ([]api.Push, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	pushes := a.pushes
	a.pushes = nil
	return pushes, nil
}

func (a *fakeAPI) Pushed(_ context.Context, _ int64, result api.PushResult) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pushed = append(a.pushed, result)
	return nil
}

type fakeSandbox struct {
	journal *journal
	spec    SandboxSpec

	started     chan struct{}
	stdin       chan string
	stdinClosed chan struct{}
	frames      chan Frame
	detached    chan struct{}
	exited      chan struct{}
	exit        Exit
	closeStdin  sync.Once
	detach      sync.Once
	finish      sync.Once

	killErr     error
	interrupted time.Time
	killed      time.Time

	commits    *Commits
	commitsErr error
	storeErr   error
	patch      string
	patchErr   error
	site       []byte
	source     []byte
	files      map[string][]byte
}

func (b *fakeSandbox) end(ending Ending) {
	b.finish.Do(func() {
		b.exit = Exit{Ending: ending}
		close(b.frames)
		close(b.exited)
	})
}

func (b *fakeSandbox) emit(lines ...string) {
	for _, line := range lines {
		b.frames <- Frame{Data: []byte(line + "\n")}
	}
}

func (b *fakeSandbox) nextInput(t *testing.T) string {
	t.Helper()
	select {
	case line := <-b.stdin:
		return line
	case <-time.After(5 * time.Hour):
		t.Fatal("nothing more was written to the sandbox")
		return ""
	}
}

func (b *fakeSandbox) awaitStdinClosed(t *testing.T) {
	t.Helper()
	select {
	case <-b.stdinClosed:
	case <-time.After(5 * time.Hour):
		t.Fatal("stdin of the sandbox was never closed")
	}
}

func (b *fakeSandbox) stdinIsOpen() bool {
	select {
	case <-b.stdinClosed:
		return false
	default:
		return true
	}
}

func (b *fakeSandbox) Start() (Stream, error) {
	b.journal.add("start %d", b.spec.TaskID)
	close(b.started)
	return fakeStream{box: b}, nil
}

func (b *fakeSandbox) Interrupt(context.Context) error {
	b.journal.add("interrupt %d", b.spec.TaskID)
	b.interrupted = time.Now()
	return b.killErr
}

func (b *fakeSandbox) Kill(context.Context) error {
	b.journal.add("kill %d", b.spec.TaskID)
	b.killed = time.Now()
	if b.killErr == nil {
		b.end(NotSaved)
	}
	return b.killErr
}

func (b *fakeSandbox) Wait(ctx context.Context) (Exit, error) {
	b.journal.add("wait %d", b.spec.TaskID)
	select {
	case <-b.exited:
		return b.exit, nil
	case <-ctx.Done():
		return Exit{}, ctx.Err()
	}
}

func (b *fakeSandbox) Remove(context.Context) error {
	b.journal.add("remove %d", b.spec.TaskID)
	b.end(NotSaved)
	return nil
}

func (b *fakeSandbox) Commits() (*Commits, error) {
	return b.commits, b.commitsErr
}

func (b *fakeSandbox) StoreCommits(ctx context.Context, repo string) error {
	b.journal.add("store %d in %s", b.spec.TaskID, filepath.Base(repo))
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.storeErr
}

func (b *fakeSandbox) Site() ([]byte, error)   { return b.site, nil }
func (b *fakeSandbox) Source() ([]byte, error) { return b.source, nil }

func (b *fakeSandbox) Files(int) ([]string, error) {
	return slices.Sorted(maps.Keys(b.files)), nil
}

func (b *fakeSandbox) File(name string) ([]byte, error) {
	if b.files[name] == nil {
		return nil, errors.New("读不出来")
	}
	return b.files[name], nil
}

func (b *fakeSandbox) SavePatch(path string) (bool, error) {
	if b.patchErr != nil || b.patch == "" {
		return false, b.patchErr
	}
	return true, os.WriteFile(path, []byte(b.patch), 0o644)
}

type fakeStream struct {
	box *fakeSandbox
}

func (s fakeStream) Next() (Frame, error) {
	select {
	case frame, ok := <-s.box.frames:
		if !ok {
			return Frame{}, io.EOF
		}
		return frame, nil
	case <-s.box.detached:
		return Frame{}, errors.New("stream closed")
	}
}

func (s fakeStream) Write(p []byte) (int, error) {
	select {
	case <-s.box.stdinClosed:
		return 0, errors.New("stdin closed")
	default:
	}
	s.box.stdin <- string(p)
	return len(p), nil
}

func (s fakeStream) CloseWrite() error {
	s.box.closeStdin.Do(func() { close(s.box.stdinClosed) })
	return nil
}

func (s fakeStream) Close() error {
	s.box.detach.Do(func() { close(s.box.detached) })
	return nil
}

type fakeSandboxes struct {
	journal   *journal
	created   chan *fakeSandbox
	leftovers []int64
	origin    string
	pushed    []PushSpec
}

func (s *fakeSandboxes) Origin(context.Context, string) (string, error) { return s.origin, nil }

func (s *fakeSandboxes) Push(_ context.Context, spec PushSpec) (string, error) {
	s.pushed = append(s.pushed, spec)
	return "main", nil
}

func (s *fakeSandboxes) Check(context.Context) error { return nil }

func (s *fakeSandboxes) RemoveLeftovers() ([]int64, error) {
	s.journal.add("remove leftovers")
	return s.leftovers, nil
}

func (s *fakeSandboxes) Create(spec SandboxSpec) (Sandbox, error) {
	s.journal.add("create %d", spec.TaskID)
	b := &fakeSandbox{
		journal:     s.journal,
		spec:        spec,
		started:     make(chan struct{}),
		stdin:       make(chan string, 16),
		stdinClosed: make(chan struct{}),
		frames:      make(chan Frame, 256),
		detached:    make(chan struct{}),
		exited:      make(chan struct{}),
	}
	s.created <- b
	return b, nil
}

type harness struct {
	t         *testing.T
	api       *fakeAPI
	sandboxes *fakeSandboxes
	runner    *Runner
	data      string
	done      chan struct{}
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	log := &journal{}
	h := &harness{
		t:         t,
		api:       &fakeAPI{journal: log},
		sandboxes: &fakeSandboxes{journal: log, created: make(chan *fakeSandbox, 8)},
		data:      t.TempDir(),
	}
	h.runner = New(Config{
		ID:          "dev",
		Version:     "test",
		Repos:       map[string]string{"ZefiroBot": "/repos/ZefiroBot/.git", "ZerinoBot": "/repos/ZerinoBot/.git"},
		DataDir:     h.data,
		Concurrency: 2,
		IdleTimeout: 20 * time.Minute,
		MaxDuration: 4 * time.Hour,
	}, h.api, fakeAgent{}, h.sandboxes, slog.New(slog.DiscardHandler))
	return h
}

func (h *harness) out(taskID int64) string {
	return h.runner.outDir(taskID)
}

func (h *harness) run(ctx context.Context, task api.Task) {
	h.done = make(chan struct{})
	go func() {
		defer close(h.done)
		h.runner.run(ctx, leaseID, task)
	}()
}

func (h *harness) start(ctx context.Context, task api.Task) *fakeSandbox {
	h.t.Helper()
	h.run(ctx, task)
	select {
	case b := <-h.sandboxes.created:
		select {
		case <-b.started:
		case <-h.done:
			h.t.Fatal("the task ended before its sandbox was started")
		}
		return b
	case <-h.done:
		h.t.Fatal("the task ended without creating a sandbox")
		return nil
	}
}

func (h *harness) wait() {
	h.t.Helper()
	select {
	case <-h.done:
	case <-time.After(6 * time.Hour):
		h.t.Fatal("the task did not end")
	}
}

const agentToken = "agent-token-AbCdEf_0123456789-xyz"

var restedUsage = Usage{CostMicroUSD: 250000, Turns: 3}

type fakeAgent struct{}

type utteranceLine struct {
	Text   string
	Urgent bool
}

func (fakeAgent) Command() []string {
	return []string{"agent", "--listen"}
}

func (fakeAgent) Env() []string {
	return []string{"AGENT_TOKEN=" + agentToken}
}

func (fakeAgent) Redact(text string) string {
	return strings.ReplaceAll(text, agentToken, redact.Hidden)
}

func (fakeAgent) Line(text string, urgent bool) []byte {
	data, _ := json.Marshal(utteranceLine{Text: text, Urgent: urgent})
	return append(data, '\n')
}

func (a fakeAgent) Parser() func(line []byte) (Event, bool) {
	var usage Usage
	return func(line []byte) (Event, bool) {
		var e Event
		if json.Unmarshal([]byte(a.Redact(string(line))), &e) != nil {
			return Event{}, false
		}
		switch {
		case e.Kind == Worked && !e.FromSubagent:
			usage.Turns++
		case e.Kind == TurnEnded:
			usage = restedUsage
		}
		e.Usage = usage
		return e, true
	}
}

func eventLine(e Event) string {
	data, _ := json.Marshal(e)
	return string(data)
}

func calling(name, detail string) string {
	return eventLine(Event{Kind: Worked, Calls: []ToolCall{{Name: name, Detail: detail}}})
}

func saying(text string) string {
	return eventLine(Event{Kind: Worked, Text: text})
}

func inputRead(text string) string {
	return eventLine(Event{Kind: InputRead, Text: text})
}

func turnEnded(text string) string {
	return eventLine(Event{Kind: TurnEnded, Text: text})
}

func failing(text string) string {
	return eventLine(Event{Kind: TurnEnded, Text: text, Failure: "编码代理出了错"})
}

func told(text string, urgent bool) string {
	return string(fakeAgent{}.Line(text, urgent))
}

func inputText(t *testing.T, line string) string {
	t.Helper()
	var said utteranceLine
	if err := json.Unmarshal([]byte(line), &said); err != nil {
		t.Fatalf("line written to the sandbox = %q: %v", line, err)
	}
	return said.Text
}
