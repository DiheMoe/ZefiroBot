package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	mcpapp "github.com/DiheMoe/ZefiroBot/internal/app/mcp"
	memoryapp "github.com/DiheMoe/ZefiroBot/internal/app/memory"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var (
	group     = plugin.Workspace{Kind: plugin.Group, ID: "g"}
	member    = plugin.Actor{ID: "member-openid", Role: plugin.RoleMember}
	superUser = plugin.Actor{ID: "super-openid", Role: plugin.RoleMember, SuperUser: true}
)

func asSuperUser[T any](t *testing.T, gate func(plugin.Actor) (T, error)) T {
	t.Helper()
	su, err := gate(superUser)
	if err != nil {
		t.Fatal(err)
	}
	return su
}

type catalogKey struct {
	protocol rules.Protocol
	model    string
}

// 嵌入别名而不是 port.Providers，否则嵌入的字段叫 Providers，挡住了同名的方法。
type providersPort = port.Providers

type fakeStore struct {
	providersPort
	port.Memories
	port.MemoryDigests
	port.AgentSettings
	port.Prices
	port.Catalog
	port.UsageLog
	mu           sync.Mutex
	settings     port.Settings
	personas     map[int64]string
	providers    []port.Provider
	llms         map[rules.Protocol]port.LLM
	drawers      map[rules.Protocol]port.ImageGenerator
	entries      map[plugin.Workspace][]rules.Entry
	memories     []rules.Memory
	lastMemoryID int64
	queue        map[plugin.Workspace][]port.Queued
	lastID       int64
	chat         map[plugin.Workspace][]port.ChatRecord
	usage        []port.UsageRecord
	stalled      string
	catalog      map[catalogKey]port.CatalogModel
	leases       map[plugin.Workspace]lease
	unfinished   map[plugin.Workspace]port.UnfinishedTurn
	answering    map[plugin.Workspace][]string
	tokens       int
	hits         map[hitKey]int64
	claims       map[string]time.Time
	startErr     error
	endTurnErr   error
	beforeFinish func()
	onRelease    func()
	skills       map[string]storedSkill
	digests      []digestRow
	lastDigestID int64
	floors       map[floorKey]time.Time
	alert        fakeAlerts
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		settings:   port.Settings{Main: port.ModelSetting{ProviderID: 1, Model: "model"}, ContextLimit: 20000, KeepTokens: 4000},
		personas:   map[int64]string{},
		providers:  []port.Provider{{ID: 1, Name: "p", Protocol: rules.Anthropic, BaseURL: "https://p.example", APIKey: "key-12345678"}},
		catalog:    map[catalogKey]port.CatalogModel{},
		entries:    map[plugin.Workspace][]rules.Entry{},
		queue:      map[plugin.Workspace][]port.Queued{},
		chat:       map[plugin.Workspace][]port.ChatRecord{},
		leases:     map[plugin.Workspace]lease{},
		unfinished: map[plugin.Workspace]port.UnfinishedTurn{},
		answering:  map[plugin.Workspace][]string{},
		hits:       map[hitKey]int64{},
		claims:     map[string]time.Time{},
		skills:     map[string]storedSkill{},
		floors:     map[floorKey]time.Time{},
	}
}

func (m *fakeStore) Providers(context.Context) ([]port.Provider, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.providers), nil
}

func (m *fakeStore) Provider(_ context.Context, id int64) (port.Provider, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.providers {
		if p.ID == id {
			return p, nil
		}
	}
	return port.Provider{}, port.ErrNotFound
}

func (*fakeStore) ManualPrice(context.Context, int64, string) (rules.Rates, error) {
	return rules.Rates{}, port.ErrNotFound
}

func (m *fakeStore) CatalogModel(_ context.Context, protocol rules.Protocol, model string) (port.CatalogModel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.catalog[catalogKey{protocol, model}]
	if !ok {
		return port.CatalogModel{}, port.ErrNotFound
	}
	return c, nil
}

func (m *fakeStore) Settings(context.Context) (port.Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings, nil
}

func (m *fakeStore) Persona(_ context.Context, id int64) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.personas[id], nil
}

func (m *fakeStore) stall(ctx context.Context, call string) error {
	m.mu.Lock()
	stalled := m.stalled == call
	m.mu.Unlock()
	if !stalled {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func (m *fakeStore) Segment(ctx context.Context, workspace plugin.Workspace) ([]rules.Entry, error) {
	if err := m.stall(ctx, "Segment"); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entries := m.entries[workspace]
	from := int64(-1)
	for i := len(entries) - 1; i >= 0; i-- {
		if st := entries[i].Start; st != nil {
			from = entries[i].Seq
			if st.FirstKept != 0 {
				from = st.FirstKept
			}
			break
		}
	}
	if from < 0 {
		return nil, nil
	}
	var out []rules.Entry
	for _, e := range entries {
		if e.Seq >= from {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *fakeStore) appendLocked(workspace plugin.Workspace, e rules.Entry) error {
	if hasNUL(e) {
		return errors.New("PostgreSQL 的 text 和 jsonb 不接受 NUL")
	}
	for _, old := range m.entries[workspace] {
		if old.Seq == e.Seq {
			return port.ErrConflict
		}
	}
	m.entries[workspace] = append(m.entries[workspace], e)
	return nil
}

func (m *fakeStore) Append(ctx context.Context, workspace plugin.Workspace, token string, e rules.Entry, _ []rules.SearchableText) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.stall(ctx, "Append"); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leases[workspace].token != token {
		return port.ErrConflict
	}
	return m.appendLocked(workspace, e)
}

func hasNUL(e rules.Entry) bool {
	if e.Reply == nil {
		return false
	}
	if strings.Contains(e.Reply.Text, "\x00") {
		return true
	}
	for _, u := range e.Reply.Uses {
		var args any
		if json.Unmarshal(u.Args, &args) == nil && strings.Contains(fmt.Sprint(args), "\x00") {
			return true
		}
	}
	return false
}

func (*fakeStore) SearchChat(context.Context, plugin.Workspace, port.ChatQuery, time.Time, int) ([]rules.SearchableText, []string, error) {
	return nil, nil, nil
}

func (m *fakeStore) QueueLen(ctx context.Context, workspace plugin.Workspace) (int, error) {
	if err := m.stall(ctx, "QueueLen"); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.queue[workspace]), nil
}

func (m *fakeStore) Enqueue(_ context.Context, workspace plugin.Workspace, msg rules.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, q := range m.queue[workspace] {
		if q.Message.ReplyTo == msg.ReplyTo {
			return nil
		}
	}
	m.lastID++
	m.queue[workspace] = append(m.queue[workspace], port.Queued{ID: m.lastID, Message: msg})
	return nil
}

func (m *fakeStore) Queue(_ context.Context, workspace plugin.Workspace) ([]port.Queued, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.queue[workspace]), nil
}

func (m *fakeStore) DropQueued(_ context.Context, workspace plugin.Workspace, token string, ids []int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leases[workspace].token != token {
		return port.ErrConflict
	}
	m.queue[workspace] = slices.DeleteFunc(m.queue[workspace], func(q port.Queued) bool { return slices.Contains(ids, q.ID) })
	return nil
}

func (m *fakeStore) CommitTurn(ctx context.Context, workspace plugin.Workspace, token string, e rules.Entry, taken, chat []int64) error {
	if err := m.stall(ctx, "CommitTurn"); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leases[workspace].token != token {
		return port.ErrConflict
	}
	if err := m.appendLocked(workspace, e); err != nil {
		return err
	}
	m.queue[workspace] = slices.DeleteFunc(m.queue[workspace], func(q port.Queued) bool { return slices.Contains(taken, q.ID) })
	m.chat[workspace] = slices.DeleteFunc(m.chat[workspace], func(c port.ChatRecord) bool { return slices.Contains(chat, c.ID) })
	m.unfinished[workspace] = port.UnfinishedTurn{Seq: e.Seq}
	delete(m.answering, workspace)
	return nil
}

func (m *fakeStore) UnfinishedTurn(_ context.Context, workspace plugin.Workspace) (port.UnfinishedTurn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	turn, ok := m.unfinished[workspace]
	if !ok {
		return port.UnfinishedTurn{}, port.ErrNotFound
	}
	return turn, nil
}

func (m *fakeStore) ResumeTurn(_ context.Context, workspace plugin.Workspace, token string, seq int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.owns(workspace, token, seq) {
		return port.ErrConflict
	}
	turn := m.unfinished[workspace]
	turn.Resumes++
	m.unfinished[workspace] = turn
	return nil
}

func (m *fakeStore) SetTurnTask(_ context.Context, workspace plugin.Workspace, token string, seq, taskID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.owns(workspace, token, seq) {
		return port.ErrConflict
	}
	turn := m.unfinished[workspace]
	turn.TaskID = taskID
	m.unfinished[workspace] = turn
	return nil
}

func (m *fakeStore) FinishTurn(ctx context.Context, workspace plugin.Workspace, token string, seq int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	hook := m.beforeFinish
	m.beforeFinish = nil
	m.mu.Unlock()
	if hook != nil {
		hook()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.owns(workspace, token, seq) {
		return port.ErrConflict
	}
	delete(m.unfinished, workspace)
	delete(m.answering, workspace)
	return nil
}

func (m *fakeStore) WaitingWorkspaces(context.Context) ([]plugin.Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var workspaces []plugin.Workspace
	add := func(workspace plugin.Workspace) {
		if !m.held(workspace) && !slices.Contains(workspaces, workspace) {
			workspaces = append(workspaces, workspace)
		}
	}
	for s, q := range m.queue {
		if len(q) > 0 {
			add(s)
		}
	}
	for s := range m.unfinished {
		add(s)
	}
	return workspaces, nil
}

func (m *fakeStore) AppendChat(_ context.Context, workspace plugin.Workspace, msg rules.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastID++
	m.chat[workspace] = append(m.chat[workspace], port.ChatRecord{ID: m.lastID, Message: msg})
	return nil
}

func (m *fakeStore) Chat(_ context.Context, workspace plugin.Workspace) ([]port.ChatRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.chat[workspace]), nil
}

func (m *fakeStore) RecordUsage(ctx context.Context, r port.UsageRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.usage = append(m.usage, r)
	return nil
}

func (m *fakeStore) SumUsage(_ context.Context, since, until time.Time) (rules.UsageSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var sum rules.UsageSummary
	costs := map[string]rules.MicroUSD{}
	for _, r := range m.usage {
		if r.Priced && !r.StartedAt.Before(since) && r.StartedAt.Before(until) {
			sum.Cost += r.Cost
			costs[r.RequesterID] += r.Cost
		}
	}
	for id, cost := range costs {
		sum.Requesters = append(sum.Requesters, rules.RequesterSpend{RequesterID: id, Spend: rules.Spend{Cost: cost}})
	}
	slices.SortFunc(sum.Requesters, func(a, b rules.RequesterSpend) int { return cmp.Compare(b.Cost, a.Cost) })
	return sum, nil
}

func (m *fakeStore) Spent(ctx context.Context, since time.Time) (rules.MicroUSD, error) {
	sum, err := m.SumUsage(ctx, since, since.AddDate(100, 0, 0))
	return sum.Cost, err
}

func (m *fakeStore) SpentBy(ctx context.Context, since time.Time, requesterID string) (rules.MicroUSD, error) {
	sum, err := m.SumUsage(ctx, since, since.AddDate(100, 0, 0))
	for _, r := range sum.Requesters {
		if r.RequesterID == requesterID {
			return r.Cost, err
		}
	}
	return 0, err
}

func (m *fakeStore) ToolCalls(_ context.Context, since time.Time, requesterID, tool string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, r := range m.usage {
		if r.RequesterID == requesterID && r.Purpose == port.PurposeTool && r.Model == tool && !r.StartedAt.Before(since) {
			n++
		}
	}
	return n, nil
}

func (m *fakeStore) spend(requesterID string, cost rules.MicroUSD) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.usage = append(m.usage, port.UsageRecord{RequesterID: requesterID, Cost: cost, Priced: true, StartedAt: time.Now()})
}

func (m *fakeStore) Claim(_ context.Context, key string, expires time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if until, ok := m.claims[key]; ok && time.Now().Before(until) {
		return false, nil
	}
	m.claims[key] = expires
	return true, nil
}

type lease struct {
	token string
	until time.Time
}

func (m *fakeStore) held(workspace plugin.Workspace) bool {
	l, ok := m.leases[workspace]
	return ok && time.Now().Before(l.until)
}

func (m *fakeStore) owns(workspace plugin.Workspace, token string, seq int64) bool {
	turn, ok := m.unfinished[workspace]
	return m.leases[workspace].token == token && ok && turn.Seq == seq
}

func (m *fakeStore) Acquire(_ context.Context, workspace plugin.Workspace, ttl time.Duration) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.held(workspace) {
		return "", false, nil
	}
	m.tokens++
	token := fmt.Sprint("t", m.tokens)
	m.leases[workspace] = lease{token: token, until: time.Now().Add(ttl)}
	delete(m.answering, workspace)
	return token, true, nil
}

func (m *fakeStore) Renew(ctx context.Context, workspace plugin.Workspace, token string, ttl time.Duration) (bool, error) {
	if err := m.stall(ctx, "Renew"); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leases[workspace].token != token {
		return false, nil
	}
	m.leases[workspace] = lease{token: token, until: time.Now().Add(ttl)}
	return true, nil
}

func (m *fakeStore) takeLease(workspace plugin.Workspace) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens++
	m.leases[workspace] = lease{token: fmt.Sprint("t", m.tokens), until: time.Now().Add(leaseTTL)}
	delete(m.answering, workspace)
}

func (m *fakeStore) StartAnswering(_ context.Context, workspace plugin.Workspace, t port.RunningTurn) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.owns(workspace, t.Token, t.Seq) {
		return false, nil
	}
	m.answering[workspace] = t.Speakers
	return true, nil
}

func (m *fakeStore) StopAnswering(_ context.Context, workspace plugin.Workspace, t port.RunningTurn) (rules.StopKind, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.endTurnErr != nil:
		return rules.NotStopped, m.endTurnErr
	case !m.owns(workspace, t.Token, t.Seq):
		return rules.NotStopped, port.ErrConflict
	}
	delete(m.answering, workspace)
	return m.unfinished[workspace].Stop, nil
}

func (m *fakeStore) RunningTurn(_ context.Context, workspace plugin.Workspace) (port.RunningTurn, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	speakers, ok := m.answering[workspace]
	if !ok || !m.held(workspace) {
		return port.RunningTurn{}, false, nil
	}
	return port.RunningTurn{Token: m.leases[workspace].token, Seq: m.unfinished[workspace].Seq, Speakers: speakers}, true, nil
}

func (m *fakeStore) RequestStop(_ context.Context, workspace plugin.Workspace, t port.RunningTurn, stop rules.StopKind) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.answering[workspace]; !ok || !m.held(workspace) || !m.owns(workspace, t.Token, t.Seq) {
		return false, nil
	}
	turn := m.unfinished[workspace]
	if turn.Stop != rules.ResetStop {
		turn.Stop = stop
	}
	m.unfinished[workspace] = turn
	return true, nil
}

func (m *fakeStore) StopRequested(_ context.Context, workspace plugin.Workspace, t port.RunningTurn) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.owns(workspace, t.Token, t.Seq) && m.unfinished[workspace].Stop != rules.NotStopped, nil
}

func (m *fakeStore) Release(_ context.Context, workspace plugin.Workspace, token string) error {
	m.mu.Lock()
	hook := m.onRelease
	m.onRelease = nil
	m.mu.Unlock()
	if hook != nil {
		hook()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leases[workspace].token == token {
		delete(m.leases, workspace)
		delete(m.answering, workspace)
	}
	return nil
}

type hitKey struct {
	openid string
	hour   int64
}

func (m *fakeStore) RecordAsk(_ context.Context, openid string, now time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := hitKey{openid, now.Unix() / int64(time.Hour/time.Second)}
	m.hits[k]++
	return m.hits[k], nil
}

func (m *fakeStore) last(workspace plugin.Workspace) rules.Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	entries := m.entries[workspace]
	return entries[len(entries)-1]
}

var errHang = errors.New("hang until the call is cancelled")

type fakeLLM struct {
	port.LLM
	mu       sync.Mutex
	requests []port.LLMRequest
	respond  func(n int, req port.LLMRequest) (port.LLMResponse, error)
	defers   bool
}

func (f *fakeLLM) Complete(ctx context.Context, req port.LLMRequest) (port.LLMResponse, error) {
	f.mu.Lock()
	n := len(f.requests)
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	resp, err := f.respond(n, req)
	if errors.Is(err, errHang) {
		select {
		case <-ctx.Done():
			return port.LLMResponse{}, ctx.Err()
		case <-time.After(2 * time.Hour):
			return port.LLMResponse{}, errors.New("the call was never cancelled")
		}
	}
	return resp, err
}

const fakeCacheTTL = 7 * time.Minute

func (f *fakeLLM) CacheTTL() time.Duration { return fakeCacheTTL }

func (f *fakeLLM) WireVersion() int { return 0 }

func (f *fakeLLM) DefersTools(string, string) bool { return f.defers }

func answer(text string, prompt int64) port.LLMResponse {
	return port.LLMResponse{Raw: []byte(`[]`), Text: text, StopReason: rules.StopEnd, Usage: rules.Usage{Input: prompt}}
}

type deliveries struct {
	mu     sync.Mutex
	got    []string
	cards  []string
	alerts []string
}

func (d *deliveries) deliver(_ context.Context, replyTo string, card *taskrules.Task, _ []port.PluginButton, text string, shown func()) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.got = append(d.got, replyTo+"|"+text)
	if card != nil {
		d.cards = append(d.cards, fmt.Sprintf("%s|任务 %d|%s", replyTo, card.ID, card.Text))
		shown()
	}
	return nil
}

func (d *deliveries) alert(_ context.Context, openid, text string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.alerts = append(d.alerts, openid+"|"+text)
	return nil
}

func noTyping(context.Context, string) func() { return func() {} }

type deliverFunc func(ctx context.Context, replyTo string, card *taskrules.Task, buttons []port.PluginButton, text string, shown func()) error

type workingFunc func(ctx context.Context, replyTo string) (stop func())

type fakeReplies struct {
	deliver deliverFunc
	working workingFunc
}

func (r fakeReplies) Deliver(ctx context.Context, _ plugin.Workspace, replyTo string, a port.AgentReply, shown func()) error {
	return r.deliver(ctx, replyTo, a.Card, a.Buttons, a.Text, shown)
}

func (r fakeReplies) ShowTyping(ctx context.Context, _ plugin.Workspace, replyTo string) func() {
	return r.working(ctx, replyTo)
}

type fakeAlerts func(ctx context.Context, openid, text string) error

func (a fakeAlerts) GlobalBudgetReached(ctx context.Context, openid string, b port.GlobalBudgetAlert) error {
	return a(ctx, openid, fmt.Sprintf("今天的花费已经到全局预算的 %d%%", b.Percent))
}

func (a fakeAlerts) SpendLimitReached(ctx context.Context, openid, provider string) error {
	return a(ctx, openid, "服务商 "+provider+" 报告花费到了上限")
}

func drain(ctx context.Context, s *Service, workspace plugin.Workspace, deliver deliverFunc, alert fakeAlerts, working workingFunc) {
	s.d.Replies = fakeReplies{deliver: deliver, working: working}
	s.d.Settings.(*fakeStore).alert = alert
	s.Drain(ctx, workspace)
}

func newService(m *fakeStore, llm *fakeLLM) *Service {
	return newServiceWith(m, llm, &switches{})
}

func newServiceWith(m *fakeStore, llm *fakeLLM, sw *switches, plugins ...plugin.Plugin) *Service {
	return New(testDeps(m, llm, sw, plugins...))
}

func testDeps(m *fakeStore, llm *fakeLLM, sw *switches, plugins ...plugin.Plugin) Deps {
	return depsWithMCP(m, llm, sw, newMCPFakes(), plugins...)
}

func depsWithMCP(m *fakeStore, llm *fakeLLM, sw *switches, f *mcpFakes, plugins ...plugin.Plugin) Deps {
	descriptors := []plugin.Descriptor{Descriptor}
	for _, p := range plugins {
		descriptors = append(descriptors, p.Descriptor)
	}
	installed := accessrules.NewInstalled(descriptors, nil)
	models := m.llmService(llm)
	return Deps{
		LLM: models,
		Memory: memoryapp.New(memoryapp.Deps{
			Memories:     m,
			Digests:      m,
			Conversation: m,
			Settings:     m,
			LLM:          models,
			Logger:       slog.New(slog.DiscardHandler),
		}),
		Settings:     m,
		Conversation: m,
		ChatRecords:  m,
		Leases:       m,
		Asks:         m,
		Access:       pluginaccess.New(pluginaccess.Deps{Installed: installed, Store: sw}),
		Plugins:      plugins,
		Skills:       m,
		ToolKeys:     toolKeys{},
		MCP: mcpapp.New(mcpapp.Deps{
			Store:     f,
			Client:    f,
			Installed: installed,
			Skills:    m,
			Logger:    slog.New(slog.DiscardHandler),
		}),
		SuperUsers:  []string{superUser.ID},
		ReplyWindow: time.Hour,
		Logger:      slog.New(slog.DiscardHandler),
	}
}

type toolKeys map[string]string

func (k toolKeys) ToolKeys(context.Context) ([]port.ToolKey, error) {
	keys := make([]port.ToolKey, 0, len(k))
	for tool, key := range k {
		service := rules.TavilyService
		switch tool {
		case rules.DeployWebsiteTool:
			service = rules.HereNowService
		case rules.CodeHostWriteTool:
			service = rules.GitHubService
		}
		keys = append(keys, port.ToolKey{Tool: tool, Service: service, APIKey: key})
	}
	return keys, nil
}

func (k toolKeys) SaveToolKey(_ context.Context, tool, _, key string) error {
	k[tool] = key
	return nil
}

func (k toolKeys) DeleteToolKey(_ context.Context, tool string) error {
	delete(k, tool)
	return nil
}

func (m *fakeStore) llmService(anthropic *fakeLLM) *llm.Service {
	m.llms = map[rules.Protocol]port.LLM{rules.Anthropic: anthropic}
	return llm.New(llm.Deps{
		Providers:       m,
		Prices:          m,
		Catalog:         m,
		Settings:        m,
		Usage:           m,
		NoticeClaims:    m,
		BudgetAlerts:    fakeAlerts(func(ctx context.Context, openid, text string) error { return m.alert(ctx, openid, text) }),
		LLMs:            m.llms,
		ImageGenerators: m.drawers,
		SuperUsers:      []string{superUser.ID},
		Logger:          slog.New(slog.DiscardHandler),
	})
}

func submit(t *testing.T, s *Service, text, replyTo string) {
	t.Helper()
	submitAs(t, s, member, text, replyTo)
}

func submitAs(t *testing.T, s *Service, actor plugin.Actor, text, replyTo string) {
	t.Helper()
	if err := s.Submit(t.Context(), group, actor, rules.Message{Nickname: "小明", Text: text, ReplyTo: replyTo}); err != nil {
		t.Fatal(err)
	}
}

func chatAs(t *testing.T, s *Service, actor plugin.Actor, text string) {
	t.Helper()
	if err := s.CollectChat(t.Context(), group, actor, rules.Message{Nickname: "小红", Text: text}); err != nil {
		t.Fatal(err)
	}
}

func submitQuoting(t *testing.T, s *Service, actor plugin.Actor, quoted, text, replyTo string) {
	t.Helper()
	if err := s.Submit(t.Context(), group, actor, rules.Message{Nickname: "小明", Text: text, Quote: &rules.Quote{Text: quoted}, ReplyTo: replyTo}); err != nil {
		t.Fatal(err)
	}
}

func lastUser(req port.LLMRequest) string {
	var texts []string
	for _, p := range req.Messages[len(req.Messages)-1].User {
		texts = append(texts, p.Text)
	}
	return strings.Join(texts, "\n")
}

func isSummary(req port.LLMRequest) bool {
	return req.System[0] == summaryPrompt
}

func TestInputsQueuedTogetherAreAnsweredInOneTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newService(m, llm)
		submit(t, s, "第一句", "m1")
		submit(t, s, "第二句", "m2")
		submit(t, s, "第三句", "m3")
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if len(llm.requests) != 1 {
			t.Fatalf("model called %d times, want 1", len(llm.requests))
		}
		text := lastUser(llm.requests[0])
		for _, want := range []string{"第一句", "第二句", "第三句"} {
			if !strings.Contains(text, want) {
				t.Fatalf("turn %q misses %q", text, want)
			}
		}
		if !slices.Equal(d.got, []string{"m3|好的"}) {
			t.Fatalf("deliveries = %q, want one reply to the newest input", d.got)
		}
	})
}

func TestInputQueuedJustBeforeTheLeaseIsReleasedIsStillAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newService(m, llm)
		m.onRelease = func() {
			late := rules.Message{SpeakerID: "u", Text: "晚到的", At: time.Now(), Addressed: true, ReplyTo: "m2"}
			if err := m.Enqueue(t.Context(), group, late); err != nil {
				t.Error(err)
			}
		}
		submit(t, s, "问题", "m1")
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if !slices.Equal(d.got, []string{"m1|好的", "m2|好的"}) {
			t.Fatalf("deliveries = %q", d.got)
		}
	})
}

func TestRunStopsWithoutReplyingWhenAnotherRunnerTookOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) {
			m.takeLease(group)
			return answer("好的", 100), nil
		}}
		s := newService(m, llm)
		submit(t, s, "问题", "m1")
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if len(d.got) != 0 {
			t.Fatalf("deliveries = %q, want none", d.got)
		}
	})
}

func TestALeaseRenewalThatFindsTheLeaseTakenByAnotherInstanceCancelsTheModelCallAndRunsNoTools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		p := &probe{}
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if n == 0 {
				m.takeLease(group)
				return port.LLMResponse{}, errHang
			}
			return calls(use("d1", "deploy", `{}`)), nil
		}}
		s := newServiceWith(m, llm, &switches{}, probePlugin("probe", p.tool("deploy", plugin.Everyone, says("已部署"))))
		submit(t, s, "问题", "m1")
		returned := drainInBackground(t, s)

		time.Sleep(renewEvery + time.Second)
		synctest.Wait()

		select {
		case <-returned:
		default:
			t.Fatal("the model call is still running after the lease renewal found the lease taken by another instance")
		}
		if ran := p.ran(); len(ran) != 0 || len(llm.requests) != 1 {
			t.Fatalf("model called %d times and tools that ran = %q, want one call and no tool", len(llm.requests), ran)
		}
	})
}

func drainInBackground(t *testing.T, s *Service) (returned <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var d deliveries
		drain(ctx, s, group, d.deliver, d.alert, noTyping)
	}()
	return done
}

func TestARunFreesItsWorkspaceOnceAStorageCallHangsPastItsTimeout(t *testing.T) {
	for _, call := range []string{"Segment", "CommitTurn", "Append", "QueueLen"} {
		t.Run(call, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newFakeStore()
				llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
				s := newService(m, llm)
				submit(t, s, "问题", "m1")
				m.stalled = call
				returned := drainInBackground(t, s)

				time.Sleep(2 * storeTimeout)
				synctest.Wait()

				select {
				case <-returned:
				default:
					t.Fatalf("Drain is still waiting for %s after %v", call, 2*storeTimeout)
				}
				if _, free, err := m.Acquire(t.Context(), group, leaseTTL); err != nil || !free {
					t.Fatalf("another instance acquiring the workspace = %v, %v, want it free", free, err)
				}
			})
		})
	}
}

func TestATurnWhoseStorageTimesOutMidAnswerIsAnsweredOnTakeoverWithoutAnApology(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if n == 0 {
				m.mu.Lock()
				m.stalled = "Append"
				m.mu.Unlock()
			}
			return answer("好的", 100), nil
		}}
		s := newService(m, llm)
		submit(t, s, "问题", "m1")
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if len(d.got) != 0 {
			t.Fatalf("deliveries = %q, want nothing while the turn can still be answered", d.got)
		}
		if _, err := m.UnfinishedTurn(t.Context(), group); err != nil {
			t.Fatalf("unfinished turn: %v, want the turn left for the instance that takes over", err)
		}

		m.mu.Lock()
		m.stalled = ""
		m.mu.Unlock()
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if !slices.Equal(d.got, []string{"m1|好的"}) {
			t.Fatalf("deliveries = %q, want the answer once the storage is back", d.got)
		}
	})
}

func TestARunWhoseLeaseRenewalsKeepFailingStopsBeforeTheLeaseExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.stalled = "Renew"
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return port.LLMResponse{}, errHang }}
		s := newService(m, llm)
		submit(t, s, "问题", "m1")
		returned := drainInBackground(t, s)

		time.Sleep(leaseTTL - renewMargin)
		synctest.Wait()

		select {
		case <-returned:
		default:
			t.Fatalf("the run is still answering %v before its lease expires, want it stopped by then so that it cannot reply alongside the instance that takes over", renewMargin)
		}
	})
}

func TestARunKeepsAnsweringThroughALeaseRenewalThatTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.stalled = "Renew"
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) {
			time.Sleep(renewEvery + time.Second)
			m.mu.Lock()
			m.stalled = ""
			m.mu.Unlock()
			time.Sleep(leaseTTL)
			return answer("好的", 100), nil
		}}
		s := newService(m, llm)
		submit(t, s, "问题", "m1")
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if !slices.Equal(d.got, []string{"m1|好的"}) || len(llm.requests) != 1 {
			t.Fatalf("deliveries = %q after %d model calls, want the answer from the one call that was running while a single renewal timed out", d.got, len(llm.requests))
		}
	})
}

func TestAStoppingInstanceFinishesTheTurnItIsAnsweringButStartsNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		answering := make(chan struct{})
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if n == 0 {
				close(answering)
				time.Sleep(time.Minute)
			}
			return answer(fmt.Sprint("回答", n), 100), nil
		}}
		deps := testDeps(m, llm, &switches{})
		stopping := make(chan struct{})
		deps.Stopping = stopping
		var d deliveries
		deps.Replies, m.alert = fakeReplies{deliver: d.deliver, working: noTyping}, d.alert
		s := New(deps)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go s.Run(ctx)
		submit(t, s, "问题", "m1")
		<-answering
		submit(t, s, "补充一句", "m2")

		close(stopping)
		time.Sleep(time.Hour)
		synctest.Wait()

		n, err := m.QueueLen(t.Context(), group)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(d.got, []string{"m1|回答0"}) || n != 1 || len(llm.requests) != 1 {
			t.Fatalf("deliveries %q, queue length %d and %d model calls an hour after the instance began stopping, want the turn in progress answered and the later input left for another instance without a model call", d.got, n, len(llm.requests))
		}
	})
}

func TestRunThatFailsBeforeTakingTheInputsStopsWithoutRetrying(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newService(m, llm)
		submit(t, s, "问题", "m1")
		m.providers = nil
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		n, err := m.QueueLen(t.Context(), group)
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 || len(d.got) != 0 || m.tokens != 1 {
			t.Fatalf("queue length %d, deliveries %q, lease acquired %d times, want 1, none and 1", n, d.got, m.tokens)
		}
	})
}

func compactAfterTheSecondReply(t *testing.T, m *fakeStore, answerRunes int, summarize func(port.LLMRequest) (port.LLMResponse, error)) (*Service, *fakeLLM) {
	t.Helper()
	m.settings.ContextLimit, m.settings.KeepTokens = 5000, 1000
	long := strings.Repeat("字", answerRunes)
	llm := &fakeLLM{respond: func(n int, req port.LLMRequest) (port.LLMResponse, error) {
		switch {
		case isSummary(req):
			return summarize(req)
		case n == 1:
			return answer(long, int64(rules.PrefixTokens(req.System, req.Tools)+6000)), nil
		}
		return answer(long, 100), nil
	}}
	s := newService(m, llm)
	var d deliveries
	submit(t, s, "第一个问题", "m1")
	drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
	submit(t, s, "第二个问题", "m2")
	drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
	return s, llm
}

func TestReplyOverTheContextLimitCompactsEarlierTurnsIntoASummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		s, llm := compactAfterTheSecondReply(t, m, 800, func(port.LLMRequest) (port.LLMResponse, error) {
			return port.LLMResponse{Text: "摘要一", StopReason: rules.StopEnd}, nil
		})

		if len(llm.requests) != 3 || !isSummary(llm.requests[2]) {
			t.Fatalf("got %d requests, want a summary request after the second reply", len(llm.requests))
		}
		if summary := m.usage[2]; summary.Purpose != port.PurposeCompaction || summary.RequesterID != member.ID {
			t.Fatalf("summary usage = %+v, want it charged to the member whose turn needed it", summary)
		}
		folded := lastUser(llm.requests[2])
		if !strings.Contains(folded, "第一个问题") || strings.Contains(folded, "第二个问题") {
			t.Fatalf("summary input = %q, want only the first turn", folded)
		}

		submit(t, s, "第三个问题", "m3")
		var d deliveries
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
		next := llm.requests[3]
		if next.Messages[0].User[0].Text != rules.SummaryText("摘要一") || !strings.Contains(next.Messages[0].User[1].Text, "第二个问题") {
			t.Fatalf("first turn after compaction = %+v", next.Messages[0].User)
		}
	})
}

func TestAConversationUnderTheContextLimitIsNotCompactedWhileThePromptAndToolsPushTheInputOverIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.settings.ContextLimit, m.settings.KeepTokens = 5000, 1000
		long := strings.Repeat("字", 800)
		llm := &fakeLLM{respond: func(_ int, req port.LLMRequest) (port.LLMResponse, error) {
			if isSummary(req) {
				return port.LLMResponse{Text: "摘要", StopReason: rules.StopEnd}, nil
			}
			prefix := rules.PrefixTokens(req.System, req.Tools)
			if prefix+4000 < 5000 {
				t.Fatalf("prefix of %d tokens is too short for the input to reach the context limit", prefix)
			}
			return answer(long, int64(prefix+4000)), nil
		}}
		s := newService(m, llm)
		var d deliveries
		submit(t, s, "第一个问题", "m1")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
		submit(t, s, "第二个问题", "m2")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		starts := 0
		for _, e := range m.entries[group] {
			if e.Start != nil {
				starts++
			}
		}
		if len(llm.requests) != 2 || starts != 1 {
			t.Fatalf("got %d requests and %d start entries, want two replies and no compaction", len(llm.requests), starts)
		}
	})
}

func TestNewPersonaTakesEffectOnlyFromTheNextSegment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.personas = map[int64]string{1: "甲", 2: "乙"}
		m.entries[group] = []rules.Entry{{Seq: 1, Start: &rules.Start{PersonaID: 1}}}
		m.settings.PersonaID = 2
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newService(m, llm)
		var d deliveries
		submit(t, s, "问题", "m1")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
		if _, err := s.Reset(t.Context(), group, plugin.Actor{ID: "owner", Role: plugin.RoleOwner}); err != nil {
			t.Fatal(err)
		}
		submit(t, s, "问题", "m2")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if !strings.Contains(llm.requests[0].System[1], "甲") || !strings.Contains(llm.requests[1].System[1], "乙") {
			t.Fatalf("personas = %q then %q", llm.requests[0].System[1], llm.requests[1].System[1])
		}
	})
}

func TestInputPastItsReplyDeadlineIsRecordedWithoutCallingTheModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newService(m, llm)
		submit(t, s, "很久以前的问题", "m1")
		time.Sleep(time.Hour)
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if len(llm.requests) != 0 || len(d.got) != 0 {
			t.Fatalf("model called %d times, %d deliveries", len(llm.requests), len(d.got))
		}
		if user := m.last(group).User; len(user) != 1 || user[0].Text != "很久以前的问题" {
			t.Fatalf("last entry = %+v", m.last(group))
		}
	})
}

func TestATurnStillTooLongAfterCompactionFailsInsteadOfCompactingAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.settings.KeepTokens = 1000
		long := strings.Repeat("字", 2000)
		m.entries[group] = []rules.Entry{
			{Seq: 1, Start: &rules.Start{}},
			{Seq: 2, User: []rules.Message{{SpeakerID: "u", Text: long, Addressed: true}}},
			{Seq: 3, Reply: &rules.Reply{Protocol: rules.Anthropic, Text: long, StopReason: rules.StopEnd}},
		}
		llm := &fakeLLM{respond: func(n int, req port.LLMRequest) (port.LLMResponse, error) {
			switch {
			case isSummary(req):
				return port.LLMResponse{Text: "摘要", StopReason: rules.StopEnd}, nil
			case n > 2:
				return answer("好的", 100), nil
			}
			return port.LLMResponse{}, fmt.Errorf("%w：测试", port.ErrContextTooLong)
		}}
		s := newService(m, llm)
		submit(t, s, "新问题", "m1")
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if len(llm.requests) != 3 || !isSummary(llm.requests[1]) || !slices.Equal(d.got, []string{"m1|" + failureText}) {
			t.Fatalf("got %d requests and deliveries %q, want the turn failed after one summary and one retry", len(llm.requests), d.got)
		}
	})
}

func TestReplyWithoutAnAnswerIsResentOnceAtTheLowestSupportedEffort(t *testing.T) {
	tests := []struct {
		name   string
		chosen rules.Effort
		first  port.LLMResponse
	}{
		{"out of tokens while thinking", rules.EffortHigh, port.LLMResponse{Raw: []byte(`[]`), Text: " \n", StopReason: rules.StopMaxTokens}},
		{"empty at the default effort", "", port.LLMResponse{Raw: []byte(`[]`), StopReason: rules.StopEnd}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newFakeStore()
				m.settings.Effort = tt.chosen
				m.settings.Main.Efforts = []rules.Effort{rules.EffortMedium, rules.EffortHigh, rules.EffortMax}
				llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
					if n == 0 {
						return tt.first, nil
					}
					return answer("答案", 100), nil
				}}
				s := newService(m, llm)
				submit(t, s, "难题", "m1")
				var d deliveries

				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

				if len(llm.requests) != 2 || llm.requests[1].Effort != rules.EffortMedium || !llm.requests[1].ForbidToolCalls {
					t.Fatalf("got %d requests, want one resend at medium with tool calls forbidden", len(llm.requests))
				}
				resent := llm.requests[1]
				resent.Effort, resent.ForbidToolCalls = llm.requests[0].Effort, false
				if !reflect.DeepEqual(resent, llm.requests[0]) {
					t.Fatal("the resent request differs in more than the effort and the ban on tool calls")
				}
				if !slices.Equal(d.got, []string{"m1|答案"}) {
					t.Fatalf("deliveries = %q", d.got)
				}
				replies := 0
				for _, e := range m.entries[group] {
					if e.Reply != nil {
						replies++
					}
				}
				if replies != 1 || m.last(group).Reply.Text != "答案" || len(m.usage) != 2 {
					t.Fatalf("%d replies in the log, last %+v, %d usage records", replies, m.last(group), len(m.usage))
				}
			})
		})
	}
}

func TestReplyWithoutAnAnswerGetsANoticeInsteadOfAResendWhenNoLowerEffortIsKnown(t *testing.T) {
	thinking := port.LLMResponse{Raw: []byte(`[]`), StopReason: rules.StopMaxTokens}
	empty := port.LLMResponse{Raw: []byte(`[]`), StopReason: rules.StopEnd}
	tests := []struct {
		name     string
		chosen   rules.Effort
		efforts  []rules.Effort
		response port.LLMResponse
		want     string
	}{
		{"efforts unknown", rules.EffortHigh, nil, thinking, rules.ReplyText("", rules.StopMaxTokens)},
		{"already at the lowest", rules.EffortMedium, []rules.Effort{rules.EffortMedium, rules.EffortHigh}, empty, rules.ReplyText("", rules.StopEnd)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newFakeStore()
				m.settings.Effort = tt.chosen
				m.settings.Main.Efforts = tt.efforts
				llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return tt.response, nil }}
				s := newService(m, llm)
				submit(t, s, "难题", "m1")
				var d deliveries

				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

				if len(llm.requests) != 1 || !slices.Equal(d.got, []string{"m1|" + tt.want}) {
					t.Fatalf("got %d requests and deliveries %q", len(llm.requests), d.got)
				}
			})
		})
	}
}

func TestCompactionAfterAReplyLeavesTheLogUnchangedWhenItGetsNoUsableSummary(t *testing.T) {
	tests := []struct {
		name    string
		summary port.LLMResponse
		err     error
	}{
		{"stopped on max tokens", port.LLMResponse{Text: "写了一半的摘要", StopReason: rules.StopMaxTokens}, nil},
		{"provider temporarily unavailable", port.LLMResponse{}, fmt.Errorf("%w：状态码 529", port.ErrUnavailable)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newFakeStore()
				m.settings.KeepTokens = 1000
				long := strings.Repeat("字", 2000)
				m.entries[group] = []rules.Entry{
					{Seq: 1, Start: &rules.Start{Summary: "旧摘要"}},
					{Seq: 2, User: []rules.Message{{SpeakerID: "u", Text: long, Addressed: true}}},
					{Seq: 3, Reply: &rules.Reply{Protocol: rules.Anthropic, Text: long, StopReason: rules.StopEnd}},
				}
				var s *Service
				llm := &fakeLLM{respond: func(n int, req port.LLMRequest) (port.LLMResponse, error) {
					if isSummary(req) {
						return tt.summary, tt.err
					}
					if n == 0 {
						submit(t, s, "第二个问题", "m2")
					}
					return answer("好的", 30000), nil
				}}
				s = newService(m, llm)
				submit(t, s, "第一个问题", "m1")
				var d deliveries

				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

				summaries := 0
				for _, req := range llm.requests {
					if isSummary(req) {
						summaries++
					}
				}
				starts := 0
				for _, e := range m.entries[group] {
					if e.Start != nil {
						starts++
					}
				}
				if summaries != 2 || starts != 1 || !slices.Equal(d.got, []string{"m1|好的", "m2|好的"}) {
					t.Fatalf("%d summary requests, %d start entries, deliveries %q", summaries, starts, d.got)
				}
			})
		})
	}
}

func TestACompactionAfterAReplyThatFailsDoesNotHoldUpTheNextInput(t *testing.T) {
	tests := []struct {
		name     string
		hang     bool
		startErr error
	}{
		{name: "the summary request hangs", hang: true},
		{name: "the start entry cannot be stored", startErr: errors.New("数据库断开了")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newFakeStore()
				m.settings.KeepTokens = 1000
				m.startErr = tt.startErr
				long := strings.Repeat("字", 2000)
				m.entries[group] = []rules.Entry{
					{Seq: 1, Start: &rules.Start{Summary: "旧摘要"}},
					{Seq: 2, User: []rules.Message{{SpeakerID: "u", Text: long, Addressed: true}}},
					{Seq: 3, Reply: &rules.Reply{Protocol: rules.Anthropic, Text: long, StopReason: rules.StopEnd}},
				}
				var s *Service
				llm := &fakeLLM{respond: func(n int, req port.LLMRequest) (port.LLMResponse, error) {
					if isSummary(req) {
						if tt.hang {
							return port.LLMResponse{}, errHang
						}
						return port.LLMResponse{Text: "新摘要", StopReason: rules.StopEnd}, nil
					}
					if n == 0 {
						submit(t, s, "第二个问题", "m2")
					}
					return answer("好的", 30000), nil
				}}
				s = newService(m, llm)
				submit(t, s, "第一个问题", "m1")
				var d deliveries

				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

				if !slices.Equal(d.got, []string{"m1|好的", "m2|好的"}) {
					t.Fatalf("deliveries = %q, want both inputs answered", d.got)
				}
			})
		})
	}
}

func TestCallStillRunningAtTheReplyDeadlineFailsTheTurnAndTheNextInputIsAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		var s *Service
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if n == 0 {
				submit(t, s, "第二个问题", "m2")
				return port.LLMResponse{}, errHang
			}
			return answer("好的", 100), nil
		}}
		s = newService(m, llm)
		submit(t, s, "第一个问题", "m1")
		time.Sleep(30 * time.Minute)
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if !slices.Equal(d.got, []string{"m1|" + lateText, "m2|好的"}) || len(m.usage) != 2 {
			t.Fatalf("deliveries %q, %d usage records", d.got, len(m.usage))
		}
	})
}

func TestForcedCompactionWithADiscardedSummaryKeepsThePreviousOneAndTheRetryIsAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.settings.KeepTokens = 1000
		long := strings.Repeat("字", 2000)
		m.entries[group] = []rules.Entry{
			{Seq: 1, Start: &rules.Start{Summary: "旧摘要"}},
			{Seq: 2, User: []rules.Message{{SpeakerID: "u", Text: long, Addressed: true}}},
			{Seq: 3, Reply: &rules.Reply{Protocol: rules.Anthropic, Text: long, StopReason: rules.StopEnd}},
		}
		llm := &fakeLLM{respond: func(n int, req port.LLMRequest) (port.LLMResponse, error) {
			switch {
			case isSummary(req):
				return port.LLMResponse{Text: "写了一半的摘要", StopReason: rules.StopMaxTokens}, nil
			case n == 0:
				return port.LLMResponse{}, fmt.Errorf("%w：测试", port.ErrContextTooLong)
			}
			return answer("好的", 100), nil
		}}
		s := newService(m, llm)
		submit(t, s, "新问题", "m1")
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if len(llm.requests) != 3 || !slices.Equal(d.got, []string{"m1|好的"}) {
			t.Fatalf("got %d requests and deliveries %q", len(llm.requests), d.got)
		}
		if retry := llm.requests[2]; len(retry.Messages) != 1 || retry.Messages[0].User[0].Text != rules.SummaryText("旧摘要") {
			t.Fatalf("retry messages = %+v, want the previous summary and the new question only", retry.Messages)
		}
	})
}

func TestForcedCompactionHitByATemporaryFailureFailsTheTurnAndTheNextTurnFoldsTheSameTurns(t *testing.T) {
	overloaded := fmt.Errorf("%w：状态码 529", port.ErrUnavailable)
	overSpent := fmt.Errorf("%w：状态码 400", port.ErrQuota)
	tests := []struct {
		name       string
		compaction bool
		fallback   bool
		fail       map[string]error
		reply      string
		alerted    string
	}{
		{name: "provider temporarily unavailable", fail: map[string]error{"model": overloaded}, reply: failureText},
		{name: "rate limited", fail: map[string]error{"model": fmt.Errorf("%w：状态码 429", port.ErrRateLimited)}, reply: failureText},
		{
			name:     "answering model temporarily unavailable and the reply deadline passes while the fallback writes",
			fallback: true,
			fail:     map[string]error{"model": overloaded, "spare-model": errHang},
			reply:    lateText,
		},
		{
			name:     "answering model temporarily unavailable and the fallback over its spend limit",
			fallback: true,
			fail:     map[string]error{"model": overloaded, "spare-model": overSpent},
			reply:    failureText,
		},
		{
			name:       "compaction model temporarily unavailable and the answering model over its spend limit",
			compaction: true,
			fail:       map[string]error{"big-model": overloaded, "model": overSpent},
			reply:      spendLimitText,
			alerted:    "p",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newFakeStore()
				m.settings.KeepTokens = 1000
				if tt.compaction {
					m.settings.Compaction = port.ModelSetting{ProviderID: 1, Model: "big-model", ContextWindow: 1000000, MaxOutput: 8000}
				}
				long := strings.Repeat("字", 2000)
				m.entries[group] = []rules.Entry{
					{Seq: 1, Start: &rules.Start{Summary: "旧摘要"}},
					{Seq: 2, User: []rules.Message{{SpeakerID: "u", Text: long, Addressed: true}}},
					{Seq: 3, Reply: &rules.Reply{Protocol: rules.Anthropic, Text: long, StopReason: rules.StopEnd}},
				}
				holdsLong := func(req port.LLMRequest) bool {
					return slices.ContainsFunc(req.Messages, func(msg rules.ModelMessage) bool {
						return slices.ContainsFunc(msg.User, func(p rules.Part) bool { return strings.Contains(p.Text, long) })
					})
				}
				var summaries []port.LLMRequest
				firstTurn := true
				llm := &fakeLLM{respond: func(_ int, req port.LLMRequest) (port.LLMResponse, error) {
					switch {
					case isSummary(req):
						summaries = append(summaries, req)
						if firstTurn {
							return port.LLMResponse{}, tt.fail[req.Model]
						}
						return port.LLMResponse{Text: "新摘要", StopReason: rules.StopEnd}, nil
					case holdsLong(req):
						return port.LLMResponse{}, fmt.Errorf("%w：测试", port.ErrContextTooLong)
					}
					return answer("好的", 100), nil
				}}
				s := newService(m, llm)
				if tt.fallback {
					s = withSpare(m, llm, &fakeLLM{respond: llm.respond})
				}
				var d deliveries

				submit(t, s, "第一个问题", "m1")
				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
				starts := 0
				for _, e := range m.entries[group] {
					if e.Start != nil {
						starts++
					}
				}
				if !slices.Equal(d.got, []string{"m1|" + tt.reply}) || starts != 1 {
					t.Fatalf("deliveries %q, %d start entries, want the turn failed and no start entry appended", d.got, starts)
				}
				alerted := tt.alerted == "" && len(d.alerts) == 0 ||
					tt.alerted != "" && len(d.alerts) == 1 && strings.HasPrefix(d.alerts[0], "super-openid|服务商 "+tt.alerted+" ")
				if !alerted {
					t.Fatalf("alerts = %q, want an alert only about the provider %q", d.alerts, tt.alerted)
				}
				firstTurn = false
				submit(t, s, "第二个问题", "m2")
				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

				if !slices.Equal(d.got, []string{"m1|" + tt.reply, "m2|好的"}) {
					t.Fatalf("deliveries = %q, want the second turn answered", d.got)
				}
				if last := summaries[len(summaries)-1]; !strings.Contains(last.Messages[0].User[0].Text, long) {
					t.Fatal("the summary written in the second turn does not fold the long turns")
				}
				if retry := llm.requests[len(llm.requests)-1]; retry.Messages[0].User[0].Text != rules.SummaryText("新摘要") {
					t.Fatalf("retry starts with %+v, want the new summary", retry.Messages[0].User)
				}
			})
		})
	}
}

func TestTurnWithAProviderWhoseKeyCannotBeOpenedFailsLikeAFailedCall(t *testing.T) {
	m := newFakeStore()
	m.providers[0].KeyUnreadable = true
	llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
	s := newService(m, llm)
	submit(t, s, "问题", "m1")
	var d deliveries

	drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

	n, err := m.QueueLen(t.Context(), group)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 || !slices.Equal(d.got, []string{"m1|" + failureText}) || len(llm.requests) != 0 {
		t.Fatalf("queue length %d, deliveries %q, %d calls", n, d.got, len(llm.requests))
	}
}

func TestSubmitAndCollectChatMarkOnlySuperUserSpeakers(t *testing.T) {
	m := newFakeStore()
	s := newService(m, &fakeLLM{})
	for i, actor := range []plugin.Actor{superUser, member} {
		if err := s.Submit(t.Context(), group, actor, rules.Message{Text: "问", ReplyTo: strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
		if err := s.CollectChat(t.Context(), group, actor, rules.Message{Text: "聊"}); err != nil {
			t.Fatal(err)
		}
	}
	queued, _ := m.Queue(t.Context(), group)
	chat, _ := m.Chat(t.Context(), group)
	if len(queued) != 2 || !queued[0].Message.SuperUser || queued[1].Message.SuperUser {
		t.Fatalf("queued = %+v", queued)
	}
	if len(chat) != 2 || !chat[0].Message.SuperUser || chat[1].Message.SuperUser {
		t.Fatalf("chat = %+v", chat)
	}
}

func TestQuestionsPastTwentyInAClockHourGetOneNoticeThenSilenceUntilTheNextHourExceptFromSuperUsers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		s := newService(m, &fakeLLM{})
		asked := 0
		ask := func(actor plugin.Actor) error {
			asked++
			workspace := plugin.Workspace{Kind: plugin.Group, ID: fmt.Sprint("g", asked)}
			return s.Submit(t.Context(), workspace, actor, rules.Message{Text: "问题", ReplyTo: fmt.Sprint("m", asked)})
		}
		time.Sleep(30 * time.Minute)

		want := make([]error, hourlyLimit+2)
		want[hourlyLimit], want[hourlyLimit+1] = ErrTooFrequent, ErrSilenced
		for i, w := range want {
			if err := ask(member); !errors.Is(err, w) {
				t.Fatalf("question %d from a member = %v, want %v", i+1, err, w)
			}
		}
		for i := range hourlyLimit + 2 {
			if err := ask(superUser); err != nil {
				t.Fatalf("question %d from a super user = %v, want it queued", i+1, err)
			}
		}
		time.Sleep(30 * time.Minute)
		if err := ask(member); err != nil {
			t.Fatalf("first question from a member in the next hour = %v, want it queued", err)
		}
	})
}

func withSpare(m *fakeStore, main, spare *fakeLLM, plugins ...plugin.Plugin) *Service {
	m.providers = append(m.providers, port.Provider{ID: 2, Name: "spare", Protocol: rules.OpenAI, BaseURL: "https://spare.example/v1", APIKey: "key-87654321"})
	m.settings.Fallback = port.ModelSetting{ProviderID: 2, Model: "spare-model"}
	deps := testDeps(m, main, &switches{}, plugins...)
	m.llms[rules.OpenAI] = spare
	return New(deps)
}

func TestAFallbackThatCannotLoadToolsOnDemandTakesOverAfterALoadWithEveryToolDeclaredUpFront(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		main := &fakeLLM{defers: true, respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if n == 0 {
				return calls(use("l1", rules.LoadToolsTool, `{"group":"probe"}`)), nil
			}
			return port.LLMResponse{}, fmt.Errorf("%w：状态码 529", port.ErrUnavailable)
		}}
		spare := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		p := &probe{}
		s := withSpare(m, main, spare, probePlugin("probe", p.tool("roll", plugin.Everyone, says("6"))))
		var d deliveries

		submit(t, s, "掷个骰子", "m1")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		deferred := func(req port.LLMRequest) []string {
			var names []string
			for _, tool := range req.Tools {
				if tool.Deferred {
					names = append(names, tool.Name)
				}
			}
			return names
		}
		if got := deferred(main.requests[0]); !slices.Equal(got, []string{rules.ListMembersTool, "roll", rules.SendMessageTool}) || !slices.Contains(toolNames(main.requests[0]), rules.LoadToolsTool) {
			t.Fatalf("the main model got %q deferred out of %q, want only list_members, roll and send_message deferred and a tool to load them", got, toolNames(main.requests[0]))
		}
		if got := lastResults(main.requests[1]); len(got) != 1 || !slices.Equal(got[0].Loads, []string{"roll"}) {
			t.Fatalf("result of load_tools = %+v, want roll loaded", got)
		}
		if len(spare.requests) != 1 {
			t.Fatalf("the fallback got %d requests, want it to take over because loading tools changes nothing", len(spare.requests))
		}
		names := toolNames(spare.requests[0])
		if got := deferred(spare.requests[0]); got != nil || !slices.Contains(names, "roll") || slices.Contains(names, rules.LoadToolsTool) {
			t.Fatalf("the fallback got %q deferred out of %q, want roll declared up front and nothing to load", got, names)
		}
	})
}

func TestATurnFallsBackWhenTheMainModelIsTemporarilyUnavailableAndTheNextTurnTriesTheMainModelFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		main := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if n == 0 {
				return port.LLMResponse{}, fmt.Errorf("%w：状态码 529", port.ErrUnavailable)
			}
			return answer("主模型的回答", 100), nil
		}}
		spare := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("备用模型的回答", 100), nil }}
		s := withSpare(m, main, spare)
		var d deliveries

		submit(t, s, "第一个问题", "m1")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
		reply := m.last(group).Reply
		submit(t, s, "第二个问题", "m2")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if !slices.Equal(d.got, []string{"m1|备用模型的回答", "m2|主模型的回答"}) {
			t.Fatalf("deliveries = %q, want the first turn answered by the fallback and the second by the main model", d.got)
		}
		if reply.Protocol != rules.OpenAI || reply.ProviderID != 2 || reply.Model != "spare-model" || spare.requests[0].Model != "spare-model" {
			t.Fatalf("first reply recorded as %s %d %s, want the fallback's protocol, provider and model", reply.Protocol, reply.ProviderID, reply.Model)
		}
		if used := m.usage[1]; used.ProviderID != 2 || used.Protocol != rules.OpenAI || used.Model != "spare-model" {
			t.Fatalf("usage of the fallback call = %+v, want it charged to the fallback provider", used)
		}
	})
}

func TestATurnDoesNotFallBackToAModelThatCannotSeeTheToolCallsItAlreadyMade(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		p := &probe{}
		main := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if n == 0 {
				return calls(use("c1", "echo", `{"q":"提醒"}`)), nil
			}
			return port.LLMResponse{}, fmt.Errorf("%w：状态码 529", port.ErrUnavailable)
		}}
		spare := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("备用模型的回答", 100), nil }}
		m.providers = append(m.providers, port.Provider{ID: 2, Name: "spare", Protocol: rules.OpenAI, BaseURL: "https://spare.example/v1", APIKey: "key-87654321"})
		m.settings.Fallback = port.ModelSetting{ProviderID: 2, Model: "spare-model"}
		deps := testDeps(m, main, &switches{}, probePlugin("probe", p.tool("echo", plugin.Everyone, says("设好了"))))
		m.llms[rules.OpenAI] = spare
		s := New(deps)
		submit(t, s, "设个提醒", "m1")
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if len(spare.requests) != 0 || len(p.ran()) != 1 || !slices.Equal(d.got, []string{"m1|" + failureText}) {
			t.Fatalf("the fallback got %d requests, the tool ran %d times, deliveries %q, want no fallback because it would not see the call already made", len(spare.requests), len(p.ran()), d.got)
		}
	})
}

func TestTheFallbackWritesTheSummaryWhenTheAnsweringModelCannot(t *testing.T) {
	tests := []struct {
		name     string
		toolCall bool
		failure  error
	}{
		{"rate limited", false, fmt.Errorf("%w：状态码 429", port.ErrRateLimited)},
		{"unavailable after the turn called a tool the fallback cannot see", true, fmt.Errorf("%w：状态码 529", port.ErrUnavailable)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newFakeStore()
				m.settings.ContextLimit, m.settings.KeepTokens = 5000, 1000
				long := strings.Repeat("字", 800)
				called := false
				main := &fakeLLM{respond: func(n int, req port.LLMRequest) (port.LLMResponse, error) {
					switch {
					case isSummary(req):
						return port.LLMResponse{}, tt.failure
					case n == 0:
						return answer(long, 100), nil
					case tt.toolCall && !called:
						called = true
						return calls(use("c1", rules.ClockTool, `{}`)), nil
					}
					return answer(long, int64(rules.PrefixTokens(req.System, req.Tools)+6000)), nil
				}}
				spare := &fakeLLM{respond: func(_ int, req port.LLMRequest) (port.LLMResponse, error) {
					if isSummary(req) {
						return port.LLMResponse{Text: "备用模型的摘要", StopReason: rules.StopEnd}, nil
					}
					return answer("备用模型的回答", 100), nil
				}}
				s := withSpare(m, main, spare)
				var d deliveries
				submit(t, s, "第一个问题", "m1")
				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
				submit(t, s, "第二个问题", "m2")
				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

				if start := m.last(group).Start; start == nil || start.Summary != "备用模型的摘要" {
					t.Fatalf("last entry = %+v, want a start entry with the summary the fallback wrote", m.last(group))
				}
				if !slices.Equal(d.got, []string{"m1|" + long, "m2|" + long}) {
					t.Fatalf("deliveries = %q, want both answers from the main model", d.got)
				}
			})
		})
	}
}

func TestCompactionFallsBackToTheMainModelWhenTheCompactionModelFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.providers = append(m.providers, port.Provider{ID: 2, Name: "cheap", Protocol: rules.Anthropic, BaseURL: "https://cheap.example", APIKey: "key-11112222"})
		m.settings.Compaction = port.ModelSetting{ProviderID: 2, Model: "cheap-model", ContextWindow: 1000000, MaxOutput: 8000}
		_, llm := compactAfterTheSecondReply(t, m, 800, func(req port.LLMRequest) (port.LLMResponse, error) {
			if req.Model == "cheap-model" {
				return port.LLMResponse{}, errors.New("调用 Anthropic：状态码 404，type=not_found_error")
			}
			return port.LLMResponse{Text: "摘要", StopReason: rules.StopEnd}, nil
		})

		var models []string
		for _, req := range llm.requests {
			if isSummary(req) {
				models = append(models, req.Model)
			}
		}
		if !slices.Equal(models, []string{"cheap-model", "model"}) {
			t.Fatalf("summaries requested from %q, want the compaction model and then the main model", models)
		}
		if start := m.last(group).Start; start == nil || start.Summary != "摘要" {
			t.Fatalf("last entry = %+v, want a start entry with the summary the main model wrote", m.last(group))
		}
	})
}

func TestWhereTheAgentWasNeverEnabledNothingIsQueuedCollectedStoppedOrReset(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		s := newServiceWith(m, &fakeLLM{}, &switches{unset: map[string]bool{Descriptor.ID: true}})
		message := rules.Message{Text: "你好", ReplyTo: "m1"}

		_, reset := s.Reset(t.Context(), group, member)
		for name, err := range map[string]error{
			"Submit":      s.Submit(t.Context(), group, member, message),
			"CollectChat": s.CollectChat(t.Context(), group, member, message),
			"Stop":        s.Stop(t.Context(), group, member),
			"Reset":       reset,
		} {
			if !errors.Is(err, ErrDisabled) {
				t.Errorf("%s = %v, want ErrDisabled", name, err)
			}
		}
		if len(m.queue[group]) != 0 || len(m.chat[group]) != 0 || len(m.entries[group]) != 0 {
			t.Errorf("queue = %+v, chat = %+v, entries = %+v, want nothing written", m.queue[group], m.chat[group], m.entries[group])
		}
	})
}

func TestMessagesSentWhileTheAgentIsOffWaitInSilenceAndTheLatestAreAnsweredOnceItIsBackOn(t *testing.T) {
	tests := []struct {
		name string
		sw   *switches
	}{
		{"off in the workspace", &switches{off: map[string]bool{Descriptor.ID: true}}},
		{"off globally", &switches{globallyOff: map[string]bool{Descriptor.ID: true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newFakeStore()
				llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
				s := newServiceWith(m, llm, tt.sw)
				var d deliveries

				for i := range queueLimit + 2 {
					submitAs(t, s, superUser, "问题", fmt.Sprint("m", i))
					drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
					time.Sleep(5 * time.Minute)
				}
				waiting := queued(m)
				if len(llm.requests) != 0 || len(d.got) != 0 || len(waiting) != queueLimit || waiting[0] != "m2" {
					t.Fatalf("while off: %d model calls, deliveries = %q, queue = %q, want the latest %d messages kept in silence", len(llm.requests), d.got, waiting, queueLimit)
				}

				clear(tt.sw.off)
				clear(tt.sw.globallyOff)
				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
				if want := fmt.Sprintf("m%d|好的", queueLimit+1); !slices.Equal(d.got, []string{want}) || len(queued(m)) != 0 {
					t.Fatalf("back on: deliveries = %q, queue = %q, want one reply to the latest message", d.got, queued(m))
				}
			})
		})
	}
}
