package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func (m *fakeStore) SaveMemory(_ context.Context, mem rules.Memory, replace int64, check func([]rules.Memory, bool) error) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var group []rules.Memory
	for _, g := range m.memories {
		if g.Scope == mem.Scope && g.Subject == mem.Subject && (g.Scope == rules.PersonMemory || g.Workspace == mem.Workspace) {
			group = append(group, g)
		}
	}
	if err := check(group, false); err != nil {
		return 0, err
	}
	m.memories = slices.DeleteFunc(m.memories, func(g rules.Memory) bool { return g.ID == replace })
	m.lastMemoryID++
	mem.ID = m.lastMemoryID
	m.memories = append(m.memories, mem)
	return mem.ID, nil
}

type floorKey struct {
	scope     rules.MemoryScope
	workspace plugin.Workspace
	subject   string
}

func (m *fakeStore) raiseFloorLocked(key floorKey, at time.Time) {
	if at.After(m.floors[key]) {
		m.floors[key] = at
	}
}

func (m *fakeStore) DeleteMemory(_ context.Context, id int64, at time.Time) (rules.Memory, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.memories, func(g rules.Memory) bool { return g.ID == id })
	if i < 0 {
		return rules.Memory{}, port.ErrNotFound
	}
	deleted := m.memories[i]
	m.memories = slices.Delete(m.memories, i, i+1)
	switch deleted.Scope {
	case rules.PersonMemory:
		m.raiseFloorLocked(floorKey{deleted.Scope, plugin.Workspace{}, deleted.Subject}, at)
	case rules.GroupMemory:
		m.raiseFloorLocked(floorKey{deleted.Scope, deleted.Workspace, ""}, at)
	}
	return deleted, nil
}

func (m *fakeStore) DigestFloors(_ context.Context, workspace plugin.Workspace, subjects []string) (rules.DigestFloors, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	floors := rules.DigestFloors{Group: m.floors[floorKey{rules.GroupMemory, workspace, ""}], People: map[string]time.Time{}}
	for _, id := range subjects {
		here, all := m.floors[floorKey{rules.PersonMemory, workspace, id}], m.floors[floorKey{rules.PersonMemory, plugin.Workspace{}, id}]
		floors.People[id] = here
		if all.After(here) {
			floors.People[id] = all
		}
	}
	return floors, nil
}

func (m *fakeStore) memoriesWhere(keep func(rules.Memory) bool) []rules.Memory {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []rules.Memory
	for _, g := range m.memories {
		if keep(g) {
			out = append(out, g)
		}
	}
	return out
}

func (m *fakeStore) MemoriesByID(_ context.Context, ids []int64) ([]rules.Memory, error) {
	return m.memoriesWhere(func(g rules.Memory) bool { return slices.Contains(ids, g.ID) }), nil
}

func (m *fakeStore) GlobalMemories(context.Context) ([]rules.Memory, error) {
	return m.memoriesWhere(func(g rules.Memory) bool { return g.Scope == rules.GlobalMemory }), nil
}

func (m *fakeStore) GroupMemories(_ context.Context, workspace plugin.Workspace) ([]rules.Memory, error) {
	return m.memoriesWhere(func(g rules.Memory) bool { return g.Scope == rules.GroupMemory && g.Workspace == workspace }), nil
}

func (m *fakeStore) PersonMemories(_ context.Context, subjects []string) ([]rules.Memory, error) {
	return m.memoriesWhere(func(g rules.Memory) bool {
		return g.Scope == rules.PersonMemory && slices.Contains(subjects, g.Subject)
	}), nil
}

type digestRow struct {
	port.DigestJob
	due time.Time
}

func (m *fakeStore) AppendStart(ctx context.Context, workspace plugin.Workspace, token string, e rules.Entry, digest *port.Digest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.startErr != nil:
		return m.startErr
	case m.leases[workspace].token != token:
		return port.ErrConflict
	}
	if err := m.appendLocked(workspace, e); err != nil {
		return err
	}
	if digest != nil {
		m.lastDigestID++
		m.digests = append(m.digests, digestRow{DigestJob: port.DigestJob{ID: m.lastDigestID, Workspace: workspace, Digest: *digest}, due: e.At})
	}
	return nil
}

func (m *fakeStore) EntriesBetween(_ context.Context, workspace plugin.Workspace, from, to int64) ([]rules.Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []rules.Entry
	for _, e := range m.entries[workspace] {
		if e.Seq >= from && e.Seq <= to {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *fakeStore) ClaimDigest(_ context.Context, lease time.Duration) (port.DigestJob, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for i := range m.digests {
		d := &m.digests[i]
		earlier := slices.ContainsFunc(m.digests[:i], func(e digestRow) bool { return e.Workspace == d.Workspace })
		if !earlier && !d.due.After(now) {
			d.due = now.Add(lease)
			d.Attempts++
			job := d.DigestJob
			job.Done = slices.Clone(job.Done)
			return job, true, nil
		}
	}
	return port.DigestJob{}, false, nil
}

func (m *fakeStore) digestAt(id int64) *digestRow {
	i := slices.IndexFunc(m.digests, func(d digestRow) bool { return d.ID == id })
	if i < 0 {
		return &digestRow{}
	}
	return &m.digests[i]
}

func (m *fakeStore) MarkDigested(_ context.Context, id int64, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.digestAt(id)
	d.Done = append(d.Done, key)
	return nil
}

func (m *fakeStore) DeleteDigest(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.digests = slices.DeleteFunc(m.digests, func(d digestRow) bool { return d.ID == id })
	return nil
}

// 整理记忆的提示词在 memory 包里，这里按 rules.DigestText 写在开头的那句认出整理记忆的请求。
func isDigest(req port.LLMRequest) bool {
	return strings.HasPrefix(lastUser(req), "要整理的是")
}

func digestRequests(llm *fakeLLM) []string {
	llm.mu.Lock()
	defer llm.mu.Unlock()
	var texts []string
	for _, req := range llm.requests {
		if isDigest(req) {
			texts = append(texts, lastUser(req))
		}
	}
	return texts
}

func digestAll(t *testing.T, s *Service) {
	t.Helper()
	var d deliveries
	s.d.Settings.(*fakeStore).alert = d.alert
	for range 20 {
		if s.d.Memory.DigestMemories(t.Context()) != 0 {
			return
		}
	}
	t.Fatal("digest jobs never ran out")
}

var admin = plugin.Actor{ID: "admin-openid", Role: plugin.RoleAdmin}

func said(actor plugin.Actor, text string) rules.Message {
	return rules.Message{SpeakerID: actor.ID, Nickname: actor.ID[:4], Text: text, At: time.Now(), Addressed: true, Role: actor.Role, SuperUser: actor.SuperUser}
}

func logEntries(m *fakeStore, workspace plugin.Workspace, entries ...rules.Entry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range entries {
		e.Seq, e.At = int64(len(m.entries[workspace])+1), time.Now()
		m.entries[workspace] = append(m.entries[workspace], e)
	}
}

func final(text string) rules.Entry {
	return rules.Entry{Reply: &rules.Reply{Protocol: rules.Anthropic, Text: text, StopReason: rules.StopEnd}}
}

func TestNoDigestJobIsRecordedOrRunWhileDigestIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer(`{"memories": []}`, 100), nil }}
		s := newService(m, llm)
		logEntries(m, group,
			rules.Entry{Start: &rules.Start{}},
			rules.Entry{User: []rules.Message{said(member, "我在北京上班")}},
			final("好的"),
		)
		m.digests = []digestRow{{DigestJob: port.DigestJob{ID: 1, Workspace: group, Digest: port.Digest{From: 2, To: 3, RequesterID: member.ID}}, due: time.Now()}}

		if _, err := s.Reset(t.Context(), group, admin); err != nil {
			t.Fatal(err)
		}
		recorded := len(m.digests)
		digestAll(t, s)

		if recorded != 1 || len(m.digests) != 0 || len(digestRequests(llm)) != 0 {
			t.Fatalf("with digest off: %d jobs after the new conversation, %d left, %d requests, want the one old job only, then none and no request", recorded, len(m.digests), len(digestRequests(llm)))
		}
	})
}

func TestEntriesDigestedAtCompactionAreNotDigestedAgainAfterANewConversation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.settings.ContextLimit, m.settings.KeepTokens, m.settings.MemoryDigest = 5000, 1000, true
		long := strings.Repeat("字", 800)
		questions := []string{"第一个问题", "第二个问题"}
		llm := &fakeLLM{respond: func(n int, req port.LLMRequest) (port.LLMResponse, error) {
			switch {
			case isSummary(req):
				return port.LLMResponse{Text: "摘要", StopReason: rules.StopEnd}, nil
			case isDigest(req):
				var notes []string
				for k, q := range questions {
					if i := strings.Index(lastUser(req), q); i >= 0 {
						number := strings.Count(lastUser(req)[:i], "\n[")
						notes = append(notes, fmt.Sprintf(`{"content": "问过第 %d 个问题", "replace": 0, "sources": [%d]}`, k, number))
					}
				}
				return answer(`{"memories": [`+strings.Join(notes, ",")+`]}`, 100), nil
			case n == 1:
				return answer(long, int64(rules.PrefixTokens(req.System, req.Tools)+6000)), nil
			}
			return answer(long, 100), nil
		}}
		s := newService(m, llm)
		var d deliveries
		for i, q := range questions {
			submit(t, s, q, fmt.Sprint("m", i))
			drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
		}
		digestAll(t, s)
		if _, err := s.Reset(t.Context(), group, admin); err != nil {
			t.Fatal(err)
		}
		digestAll(t, s)

		for k, q := range questions {
			asked := 0
			for _, r := range digestRequests(llm) {
				asked += strings.Count(r, q)
			}
			written := m.memoriesWhere(func(g rules.Memory) bool { return g.Content == fmt.Sprintf("问过第 %d 个问题", k) })
			if asked != 1 || len(written) != 1 {
				t.Errorf("%s was in %d digest requests and written %d times, want once each", q, asked, len(written))
			}
		}
	})
}
