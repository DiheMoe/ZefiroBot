package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func newAgentStores(t *testing.T) (*Conversation, *Providers, *pgxpool.Pool) {
	t.Helper()
	pool := newPlatformDatabase(t)
	box := encryption.New([32]byte{1})
	return NewConversation(pool), NewProviders(pool, box), pool
}

func TestSegmentStartsAtTheFirstKeptEntryOfTheLatestStartAndKeepsItsPrunePoint(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token := lease(t, store, group)
	now := time.Now()
	msg := agent.Message{SpeakerID: "u", Nickname: "小明", Text: "你好", At: now, Addressed: true, ReplyTo: "m1"}
	raw := []byte(`[{"type":"thinking","thinking":"","signature":"sig"},{"type":"text","text":"好"}]`)
	entries := []agent.Entry{
		{Seq: 1, Start: &agent.Start{}},
		{Seq: 2, User: []agent.Message{msg}},
		{Seq: 3, Reply: &agent.Reply{Protocol: agent.Anthropic, ProviderID: 7, Model: "m", Raw: raw, Text: "好", StopReason: agent.StopEnd}},
		{Seq: 4, User: []agent.Message{msg}},
		{Seq: 5, Reply: &agent.Reply{Protocol: agent.Anthropic, Raw: raw, Text: "好", StopReason: agent.StopEnd}},
		{Seq: 6, Start: &agent.Start{PersonaID: 0, Summary: "摘要", FirstKept: 4, PrunedBefore: 5}},
		{Seq: 7, User: []agent.Message{msg}},
	}
	for _, e := range entries {
		e.At = now
		if err := store.Append(ctx, group, token, e, nil); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.Segment(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	var seqs []int64
	for _, e := range got {
		seqs = append(seqs, e.Seq)
	}
	if !slices.Equal(seqs, []int64{4, 5, 6, 7}) {
		t.Fatalf("segment = %v, want [4 5 6 7]", seqs)
	}
	if got[2].Start == nil || got[2].Start.FirstKept != 4 || got[2].Start.PrunedBefore != 5 {
		t.Fatalf("start = %+v, want the first kept entry 4 and the prune point 5", got[2].Start)
	}
}

// 读回的时间在本地时区，工具调用的参数经过 jsonb 以后被重新排版，比较之前换回写入时的写法。
func normalizeEntries(t *testing.T, entries []agent.Entry) {
	t.Helper()
	for i := range entries {
		entries[i].At = entries[i].At.UTC()
		for j := range entries[i].User {
			entries[i].User[j].At = entries[i].User[j].At.UTC()
		}
		if r := entries[i].Reply; r != nil {
			for k, u := range r.Uses {
				var compact bytes.Buffer
				if err := json.Compact(&compact, u.Args); err != nil {
					t.Fatal(err)
				}
				r.Uses[k].Args = compact.Bytes()
			}
		}
	}
}

// 样例要给每个字段都填上值，因为消息的字段在好几处逐个抄写，样例里没有的新字段漏抄了也没有测试失败。
func fillsEveryField(t *testing.T, samples []agent.Message, notStored ...string) {
	t.Helper()
	for i, f := range reflect.VisibleFields(reflect.TypeFor[agent.Message]()) {
		filled := slices.ContainsFunc(samples, func(m agent.Message) bool { return !reflect.ValueOf(m).Field(i).IsZero() })
		if filled == slices.Contains(notStored, f.Name) {
			t.Fatalf("a sample sets Message.%s = %v, want every stored field set and no other", f.Name, filled)
		}
	}
}

func TestAnEntryReadsBackEveryFieldItWasAppendedWithExceptImageAddresses(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token := lease(t, store, group)
	at := time.Now().UTC().Truncate(time.Microsecond)
	chat := agent.Message{SpeakerID: "b", Nickname: "小红", Text: "群聊", Images: []agent.Image{{DownloadURL: "https://multimedia.nt.qq.com.cn/d?rkey=secret"}}, At: at}
	boss := agent.Message{
		SpeakerID: "a",
		Nickname:  "老板",
		Text:      "看图",
		Voices:    []string{"你好", ""},
		Images: []agent.Image{
			{DownloadURL: "https://multimedia.nt.qq.com.cn/a?rkey=secret", Key: "images/a", ContentType: "image/png", Width: 30, Height: 20},
			{DownloadURL: "https://multimedia.nt.qq.com.cn/c?rkey=secret", Skipped: agent.SkippedOverLimit},
		},
		Quote:     &agent.Quote{Text: "原话", Voices: []string{"引用的语音"}, Images: []agent.Image{{DownloadURL: "https://multimedia.nt.qq.com.cn/b?rkey=secret", Skipped: agent.SkippedUnreadable}}},
		At:        at,
		Addressed: true,
		ReplyTo:   "m1",
		SuperUser: true,
		Role:      plugin.RoleAdmin,
	}
	fillsEveryField(t, []agent.Message{chat, boss})
	start := &agent.Start{
		PersonaID: 9,
		Summary:   "摘要",
		Recalls: []agent.Recall{
			{Scope: agent.GroupMemory, IDs: []int64{3}, Text: "[群记忆]\n#3 周五开黑"},
			{Scope: agent.GlobalMemory, IDs: []int64{1}, Text: "[全局记忆]\n#1 主人是小红"},
		},
		Skills: []skill.Summary{{Name: "pdf-forms", Description: "填 PDF 表单", Hash: "h1"}},
	}
	user := agent.Entry{
		Seq:         2,
		At:          at,
		User:        []agent.Message{chat, boss},
		Recalls:     []agent.Recall{{Scope: agent.PersonMemory, Subject: "a", IDs: []int64{5, 6}, Text: "[老板｜a 的个人记忆]\n#5 希望被叫老板\n#6 在学 Go"}},
		Forgotten:   []int64{4},
		TaskUpdates: []string{"任务 1（分析）已经结束，状态：成功"},
	}
	call := &agent.Reply{
		Protocol:   agent.Anthropic,
		ProviderID: 7,
		Model:      "m",
		Effort:     agent.EffortHigh,
		Raw:        []byte(`[{"type":"thinking","thinking":"","signature":"sig"},{"type":"tool_use","id":"toolu_1","name":"web_search","input":{"query":"天气"}}]`),
		Text:       "我查一下",
		StopReason: agent.StopToolUse,
		Uses: []agent.ToolUse{
			{ID: "toolu_1", Name: "web_search", Args: []byte(`{"query":"天气"}`)},
			{ID: "toolu_2", Name: "clock", Args: []byte(`{}`)},
			{ID: "toolu_3", Name: "run_code", Args: []byte(`{"code":"print(1)"}`)},
			{ID: "toolu_4", Name: "load_tools", Args: []byte(`{"group":"task"}`)},
		},
		Fingerprint: "abc123",
	}
	results := []agent.ToolResult{
		{UseID: "toolu_1", Name: "web_search", Text: "共 0 条结果。", Restored: true},
		{UseID: "toolu_2", Name: "clock", Text: "工具 clock 出错了。", Error: true, ClosesTools: true},
		{UseID: "toolu_3", Name: "run_code", Text: "见 https://example.com/a", Script: &agent.ScriptRecord{
			Links: []string{"https://example.com/a"},
			Calls: []agent.ScriptCall{{Name: "web_search", Args: `{"query":"天气"}`, Error: true, Duration: 120 * time.Millisecond}},
		}},
		{UseID: "toolu_4", Name: "load_tools", Text: "加载好了", Loads: []string{"start_task", "task_status"}},
		{UseID: "toolu_5", Name: "generate_image", Text: "图片画好了", ImageKey: "images/abc"},
		{UseID: "toolu_6", Name: "get_avatar", Text: "取到了头像", ModelImage: &agent.Image{Key: "images/def", ContentType: "image/jpeg", Width: 640, Height: 640}},
	}
	final := &agent.Reply{Protocol: agent.Anthropic, Raw: []byte(`[]`), Text: "晴", StopReason: agent.StopEnd}
	entries := []agent.Entry{
		{Seq: 1, At: at, Start: start},
		user,
		{Seq: 3, At: at, Reply: call},
		{Seq: 4, At: at, Results: results},
		{Seq: 5, At: at, Reply: final},
	}
	for _, e := range entries {
		if err := store.Append(ctx, group, token, e, nil); err != nil {
			t.Fatalf("Append entry %d: %v", e.Seq, err)
		}
	}

	got, err := store.Segment(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	normalizeEntries(t, got)
	chat.Images = []agent.Image{{}}
	boss.Images = []agent.Image{{Key: "images/a", ContentType: "image/png", Width: 30, Height: 20}, {Skipped: agent.SkippedOverLimit}}
	boss.Quote = &agent.Quote{Text: "原话", Voices: []string{"引用的语音"}, Images: []agent.Image{{Skipped: agent.SkippedUnreadable}}}
	user.User = []agent.Message{chat, boss}
	entries[1] = user
	if !reflect.DeepEqual(got, entries) {
		t.Fatalf("segment = %+v, want %+v", got, entries)
	}
}

func TestAQueuedInputReadsBackEveryFieldItWasEnqueuedWith(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	at := time.Now().UTC().Truncate(time.Microsecond)
	want := []agent.Message{
		{
			SpeakerID: "a",
			Nickname:  "老板",
			Text:      "看图",
			Voices:    []string{"你好", ""},
			Images:    []agent.Image{{DownloadURL: "https://multimedia.nt.qq.com.cn/a?rkey=secret"}},
			Quote:     &agent.Quote{Text: "原话", Voices: []string{"引用的语音"}, Images: []agent.Image{{DownloadURL: "https://multimedia.nt.qq.com.cn/b?rkey=secret"}}},
			At:        at,
			Addressed: true,
			ReplyTo:   "m1",
			SuperUser: true,
			Role:      plugin.RoleAdmin,
		},
		{SpeakerID: "b", Text: "二", At: at, Addressed: true, ReplyTo: "m2"},
	}
	fillsEveryField(t, want)
	for _, m := range want {
		if err := store.Enqueue(ctx, group, m); err != nil {
			t.Fatal(err)
		}
	}

	queued, err := store.Queue(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]agent.Message, len(queued))
	for i, q := range queued {
		got[i] = q.Message
		got[i].At = got[i].At.UTC()
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("queue = %+v, want %+v", got, want)
	}
}

func TestAChatRecordReadsBackEveryFieldItWasAppendedWith(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	at := time.Now().UTC().Truncate(time.Microsecond)
	want := []agent.Message{
		{
			SpeakerID: "a",
			Nickname:  "老板",
			Text:      "看图",
			Voices:    []string{"你好", ""},
			Images:    []agent.Image{{DownloadURL: "https://multimedia.nt.qq.com.cn/a"}},
			Quote:     &agent.Quote{Text: "原话", Voices: []string{"引用的语音"}, Images: make([]agent.Image, 2)},
			At:        at,
			SuperUser: true,
		},
		{SpeakerID: "b", Text: "二", At: at},
	}
	fillsEveryField(t, want, "Addressed", "ReplyTo", "Role")
	for _, m := range want {
		if err := store.AppendChat(ctx, group, m); err != nil {
			t.Fatal(err)
		}
	}

	records, err := store.Chat(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]agent.Message, len(records))
	for i, r := range records {
		got[i] = r.Message
		got[i].At = got[i].At.UTC()
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("chat = %+v, want %+v", got, want)
	}
}

func TestCommitTurnRemovesOnlyTheInputsItTook(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token := lease(t, store, group)
	now := time.Now()
	first := agent.Message{SpeakerID: "u", Text: "一", At: now, Addressed: true, ReplyTo: "m1"}
	second := agent.Message{SpeakerID: "u", Text: "二", At: now, Addressed: true, ReplyTo: "m2"}
	for _, m := range []agent.Message{first, first, second} {
		if err := store.Enqueue(ctx, group, m); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := store.QueueLen(ctx, group); err != nil || n != 2 {
		t.Fatalf("QueueLen = %d, %v, want 2 because the duplicate is ignored", n, err)
	}
	queued, err := store.Queue(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, group, token, agent.Entry{Seq: 1, At: now, Start: &agent.Start{}}, nil); err != nil {
		t.Fatal(err)
	}
	turn := agent.Entry{Seq: 2, At: now, User: []agent.Message{queued[0].Message}}
	if err := store.CommitTurn(ctx, group, token, turn, []int64{queued[0].ID}, nil); err != nil {
		t.Fatal(err)
	}
	left, err := store.Queue(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Message.ReplyTo != "m2" {
		t.Fatalf("queue after commit = %+v", left)
	}
	if err := store.CommitTurn(ctx, group, token, turn, []int64{left[0].ID}, nil); !errors.Is(err, port.ErrConflict) {
		t.Fatalf("commit with a taken sequence = %v, want ErrConflict", err)
	}
	if left, _ = store.Queue(ctx, group); len(left) != 1 {
		t.Fatal("a failed commit must not remove inputs")
	}
}

func TestChatKeepsOnlyTheNewestRecordsUpToTheLimit(t *testing.T) {
	ctx := context.Background()
	store, _, pool := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	for i := range agent.ChatKept + 5 {
		m := agent.Message{SpeakerID: "u", Nickname: "小明", Text: strconv.Itoa(i), At: time.Now()}
		if err := store.AppendChat(ctx, group, m); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.Chat(ctx, group)
	if err != nil || len(got) != agent.ChatKept {
		t.Fatalf("Chat = %d records, %v, want %d", len(got), err, agent.ChatKept)
	}
	if first, last := got[0].Message, got[agent.ChatKept-1].Message; first.Text != "5" || last.Text != strconv.Itoa(agent.ChatKept+4) || first.Nickname != "小明" {
		t.Fatalf("Chat runs from %+v to %+v, want the newest %d from oldest to newest", first, last, agent.ChatKept)
	}
	var stored int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM platform.agent_chat").Scan(&stored); err != nil || stored != agent.ChatKept {
		t.Fatalf("%d records stored, %v, want the older ones deleted as the newer ones came in", stored, err)
	}
}

func TestCommittingATurnRemovesTheChatItReadAndKeepsWhatCameAfter(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token := lease(t, store, group)
	now := time.Now()
	chat := func(text string) {
		t.Helper()
		if err := store.AppendChat(ctx, group, agent.Message{SpeakerID: "b", Text: text, At: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Enqueue(ctx, group, agent.Message{SpeakerID: "u", Text: "问", At: now, Addressed: true, ReplyTo: "m1"}); err != nil {
		t.Fatal(err)
	}
	chat("一")
	chat("二")
	read, err := store.Chat(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	chat("三")
	queued, err := store.Queue(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, group, token, agent.Entry{Seq: 1, At: now, Start: &agent.Start{}}, nil); err != nil {
		t.Fatal(err)
	}
	turn := agent.Entry{Seq: 2, At: now, User: []agent.Message{read[0].Message, read[1].Message, queued[0].Message}}
	if err := store.CommitTurn(ctx, group, token, turn, []int64{queued[0].ID}, []int64{read[0].ID, read[1].ID}); err != nil {
		t.Fatal(err)
	}

	left, err := store.Chat(ctx, group)
	if err != nil || len(left) != 1 || left[0].Message.Text != "三" {
		t.Fatalf("Chat after the commit = %+v, %v, want only the record that came after the read", left, err)
	}
}

func TestProviderKeyIsEncryptedAtRestAndBoundToItsName(t *testing.T) {
	ctx := context.Background()
	_, providers, pool := newAgentStores(t)
	now := time.Now()
	for _, p := range []port.Provider{
		{Name: "relay", Protocol: agent.Anthropic, BaseURL: "https://relay.example", APIKey: "sk-secret-abcd1234"},
		{Name: "official", Protocol: agent.Anthropic, BaseURL: "https://official.example", APIKey: "sk-other-key-9876"},
	} {
		if err := providers.AddProvider(ctx, p, now); err != nil {
			t.Fatal(err)
		}
	}
	var stored []byte
	if err := pool.QueryRow(ctx, "SELECT api_key FROM platform.llm_providers WHERE name = 'relay'").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte("sk-secret")) {
		t.Fatal("the key is stored in plain text")
	}
	got, err := providers.ProviderByName(ctx, "relay")
	if err != nil || got.APIKey != "sk-secret-abcd1234" || got.KeyLast4 != "1234" {
		t.Fatalf("ProviderByName = %+v, %v", got, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE platform.llm_providers SET api_key = $1 WHERE name = 'official'", stored); err != nil {
		t.Fatal(err)
	}
	if moved, err := providers.ProviderByName(ctx, "official"); err != nil || !moved.KeyUnreadable || moved.APIKey != "" {
		t.Fatalf("a key moved to another provider read %q, %v, want it unreadable", moved.APIKey, err)
	}
}

func TestAToolKeyIsEncryptedAtRestAndUnreadableInAnotherToolsRowOrWithAnotherMasterKey(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	storeWith := func(masterKey byte) *ToolKeys {
		box := encryption.New([32]byte{masterKey})
		return NewToolKeys(pool, box)
	}
	keys := storeWith(1)
	for _, key := range []string{"tvly-first-1111", "tvly-secret-1234"} {
		if err := keys.SaveToolKey(ctx, agent.WebSearchTool, agent.TavilyService, key); err != nil {
			t.Fatal(err)
		}
	}
	var stored []byte
	if err := pool.QueryRow(ctx, "SELECT api_key FROM platform.tool_keys").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte("tvly-secret")) {
		t.Fatal("the key is stored in plain text")
	}
	want := port.ToolKey{Tool: agent.WebSearchTool, Service: agent.TavilyService, APIKey: "tvly-secret-1234", KeyLast4: "1234"}
	if got, err := keys.ToolKeys(ctx); err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("ToolKeys = %+v, %v, want only the newest key", got, err)
	}
	want.APIKey, want.KeyUnreadable = "", true
	if got, err := storeWith(2).ToolKeys(ctx); err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("ToolKeys with another master key = %+v, %v, want it marked unreadable", got, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE platform.tool_keys SET tool = $1", agent.GenerateImageTool); err != nil {
		t.Fatal(err)
	}
	want.Tool = agent.GenerateImageTool
	if got, err := keys.ToolKeys(ctx); err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("a key moved to another tool = %+v, %v, want it unreadable", got, err)
	}
}

func TestProviderWithAKeyFromAnotherMasterKeyIsListedMarkedAndReadableAgainAfterANewKey(t *testing.T) {
	ctx := context.Background()
	_, providers, pool := newAgentStores(t)
	other := encryption.New([32]byte{2})
	now := time.Now()
	if err := providers.AddProvider(ctx, port.Provider{Name: "good", Protocol: agent.Anthropic, BaseURL: "https://good.example", APIKey: "sk-good-1111"}, now); err != nil {
		t.Fatal(err)
	}
	if err := NewProviders(pool, other).AddProvider(ctx, port.Provider{Name: "stale", Protocol: agent.OpenAI, BaseURL: "https://stale.example", APIKey: "sk-stale-2222"}, now); err != nil {
		t.Fatal(err)
	}

	list, err := providers.Providers(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("Providers = %+v, %v, want both providers", list, err)
	}
	for _, p := range list {
		stale := p.Name == "stale"
		if p.KeyUnreadable != stale || (stale && (p.APIKey != "" || p.KeyLast4 != "2222" || p.Protocol != agent.OpenAI || p.BaseURL != "https://stale.example")) {
			t.Fatalf("listed provider %+v", p)
		}
	}
	got, err := providers.ProviderByName(ctx, "stale")
	if err != nil || !got.KeyUnreadable || got.ID == 0 || got.APIKey != "" {
		t.Fatalf("ProviderByName = %+v, %v", got, err)
	}
	if byID, err := providers.Provider(ctx, got.ID); err != nil || !byID.KeyUnreadable || byID.APIKey != "" {
		t.Fatalf("Provider by ID = %+v, %v, want it marked unreadable", byID, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE platform.llm_providers SET base_url = 'https://moved.example' WHERE name = 'stale'`); err != nil {
		t.Fatal(err)
	}
	if err := providers.UpdateProvider(ctx, "stale", "", "sk-new-3333", now); err != nil {
		t.Fatal(err)
	}
	if got, err = providers.ProviderByName(ctx, "stale"); err != nil || got.APIKey != "sk-new-3333" || got.KeyUnreadable || got.BaseURL != "https://moved.example" {
		t.Fatalf("ProviderByName after the update = %+v, %v", got, err)
	}
}

func TestSettingsReadBackThePersonaAndEachModelApartAndKeepTheModelsProvidersFromBeingDeleted(t *testing.T) {
	ctx := context.Background()
	_, providers, pool := newAgentStores(t)
	store := NewAgentSettings(pool)
	ids := map[string]int64{}
	for _, name := range []string{"main", "cheap", "spare", "drawing"} {
		if err := providers.AddProvider(ctx, port.Provider{Name: name, Protocol: agent.Anthropic, BaseURL: "https://" + name + ".example", APIKey: "sk-" + name + "-1234"}, time.Now()); err != nil {
			t.Fatal(err)
		}
		p, err := providers.ProviderByName(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = p.ID
	}
	want, err := store.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want.Main = port.ModelSetting{ProviderID: ids["main"], Model: "big", ContextWindow: 1000000, MaxOutput: 128000, Efforts: []agent.Effort{agent.EffortLow, agent.EffortMax}, Verified: true}
	want.Compaction = port.ModelSetting{ProviderID: ids["cheap"], Model: "small", ContextWindow: 200000, MaxOutput: 8000, Efforts: []agent.Effort{}, Verified: true}
	want.Fallback = port.ModelSetting{ProviderID: ids["spare"], Model: "other"}
	want.Image = port.ImageSetting{ProviderID: ids["drawing"], Model: agent.GPTImage25Flare}
	want.PersonaID, err = store.AddPersona(ctx, "你是一只猫。", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.UpdateSettings(ctx, func(s *port.Settings) error {
		*s = want
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	got, err := store.Settings(ctx)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Settings = %+v, %v, want %+v", got, err, want)
	}
	if text, err := store.Persona(ctx, got.PersonaID); err != nil || text != "你是一只猫。" {
		t.Fatalf("Persona(%d) = %q, %v, want the text it was added with", got.PersonaID, text, err)
	}
	for _, name := range []string{"cheap", "spare", "drawing"} {
		if err := providers.DeleteProvider(ctx, name); !errors.Is(err, port.ErrConflict) {
			t.Fatalf("deleting the provider %s of a chosen model = %v, want ErrConflict", name, err)
		}
	}
}

func TestOverlappingSettingsUpdatesOfDifferentItemsBothTakeEffect(t *testing.T) {
	ctx := context.Background()
	_, providers, pool := newAgentStores(t)
	store := NewAgentSettings(pool)
	if err := providers.AddProvider(ctx, port.Provider{Name: "main", Protocol: agent.Anthropic, BaseURL: "https://main.example", APIKey: "sk-main-1234"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	p, err := providers.ProviderByName(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	reading := make(chan struct{})
	resume := make(chan struct{})
	modelSaved := make(chan error, 1)
	go func() {
		_, err := store.UpdateSettings(ctx, func(s *port.Settings) error {
			close(reading)
			<-resume
			s.Main = port.ModelSetting{ProviderID: p.ID, Model: "big"}
			return nil
		})
		modelSaved <- err
	}()
	select {
	case <-reading:
	case err := <-modelSaved:
		t.Fatalf("the model update finished without reading the settings: %v", err)
	}
	effortSaved := make(chan error, 1)
	go func() {
		_, err := store.UpdateSettings(ctx, func(s *port.Settings) error {
			s.Effort = agent.EffortHigh
			return nil
		})
		effortSaved <- err
	}()
	pgtest.WaitForLockWaiters(t, pool, func(waiting int) bool { return waiting > 0 || len(effortSaved) > 0 })
	close(resume)
	for _, saved := range []chan error{modelSaved, effortSaved} {
		if err := <-saved; err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Main.ProviderID != p.ID || got.Main.Model != "big" || got.Effort != agent.EffortHigh {
		t.Fatalf("Settings after both updates = %+v, want the model big and the effort high", got)
	}
}

func TestDeletingAProviderInUseIsRefusedWithoutWaitingForAnOpenSettingsUpdate(t *testing.T) {
	ctx := context.Background()
	_, providers, pool := newAgentStores(t)
	store := NewAgentSettings(pool)
	if err := providers.AddProvider(ctx, port.Provider{Name: "main", Protocol: agent.Anthropic, BaseURL: "https://main.example", APIKey: "sk-main-1234"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	p, err := providers.ProviderByName(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateSettings(ctx, func(s *port.Settings) error {
		s.Main = port.ModelSetting{ProviderID: p.ID, Model: "big"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reading := make(chan struct{})
	resume := make(chan struct{})
	updated := make(chan error, 1)
	go func() {
		_, err := store.UpdateSettings(ctx, func(s *port.Settings) error {
			close(reading)
			<-resume
			s.Fallback = port.ModelSetting{ProviderID: p.ID, Model: "spare"}
			return nil
		})
		updated <- err
	}()
	select {
	case <-reading:
	case err := <-updated:
		t.Fatalf("the update finished without reading the settings: %v", err)
	}
	deleteCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = providers.DeleteProvider(deleteCtx, "main")
	cancel()
	close(resume)
	if !errors.Is(err, port.ErrConflict) {
		t.Fatalf("deleting the provider in use during a settings update = %v, want ErrConflict", err)
	}
	if err := <-updated; err != nil {
		t.Fatal(err)
	}
}

func TestCommitTurnRejectsAnInputThatIsAlreadyConsumed(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token := lease(t, store, group)
	now := time.Now()
	if err := store.Enqueue(ctx, group, agent.Message{SpeakerID: "u", Text: "一", At: now, Addressed: true, ReplyTo: "m1"}); err != nil {
		t.Fatal(err)
	}
	queued, err := store.Queue(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, group, token, agent.Entry{Seq: 1, At: now, Start: &agent.Start{}}, nil); err != nil {
		t.Fatal(err)
	}
	first := agent.Entry{Seq: 2, At: now, User: []agent.Message{queued[0].Message}}
	if err := store.CommitTurn(ctx, group, token, first, []int64{queued[0].ID}, nil); err != nil {
		t.Fatal(err)
	}
	second := agent.Entry{Seq: 3, At: now, User: []agent.Message{queued[0].Message}}
	if err := store.CommitTurn(ctx, group, token, second, []int64{queued[0].ID}, nil); !errors.Is(err, port.ErrConflict) {
		t.Fatalf("commit of a consumed input = %v, want ErrConflict", err)
	}
	segment, err := store.Segment(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	if len(segment) != 2 {
		t.Fatalf("segment has %d entries, want 2 because the rejected commit must not insert", len(segment))
	}
}

func TestAnUnfinishedTurnIsListedForTakeoverOnlyWhileNobodyHoldsItsLease(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	private := plugin.Workspace{Kind: plugin.Private, ID: "u"}
	now := time.Now()
	for _, w := range []plugin.Workspace{group, private} {
		if err := store.Enqueue(ctx, w, agent.Message{SpeakerID: "u", Text: "一", At: now, Addressed: true, ReplyTo: "m1"}); err != nil {
			t.Fatal(err)
		}
	}
	queued, err := store.Queue(ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := store.Acquire(ctx, group, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, group, token, agent.Entry{Seq: 1, At: now, Start: &agent.Start{}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.CommitTurn(ctx, group, token, agent.Entry{Seq: 2, At: now, User: []agent.Message{queued[0].Message}}, []int64{queued[0].ID}, nil); err != nil {
		t.Fatal(err)
	}

	if got, err := store.UnfinishedTurn(ctx, group); err != nil || got != (port.UnfinishedTurn{Seq: 2}) {
		t.Fatalf("UnfinishedTurn after the commit = %+v, %v", got, err)
	}
	if waiting, err := store.WaitingWorkspaces(ctx); err != nil || !slices.Equal(waiting, []plugin.Workspace{private}) {
		t.Fatalf("WaitingWorkspaces while the group's lease is held = %v, %v, want only the private workspace with a queued input", waiting, err)
	}
	if _, err := store.Renew(ctx, group, token, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	waiting, err := store.WaitingWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(waiting, func(a, b plugin.Workspace) int { return strings.Compare(string(a.Kind), string(b.Kind)) })
	if !slices.Equal(waiting, []plugin.Workspace{group, private}) {
		t.Fatalf("WaitingWorkspaces after the group's lease expired = %v, want the workspace with the unfinished turn and the one with a queued input", waiting)
	}
	if err := store.ResumeTurn(ctx, group, token, 2); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTurnTask(ctx, group, token, 2, 7); err != nil {
		t.Fatal(err)
	}
	want := port.UnfinishedTurn{Seq: 2, Resumes: 1, TaskID: 7}
	if got, err := store.UnfinishedTurn(ctx, group); err != nil || got != want {
		t.Fatalf("UnfinishedTurn = %+v, %v, want %+v", got, err, want)
	}
	if ok, err := store.StartAnswering(ctx, group, port.RunningTurn{Token: token, Seq: 2, Speakers: []string{"u"}}); err != nil || !ok {
		t.Fatalf("StartAnswering = %v, %v", ok, err)
	}
	if err := store.FinishTurn(ctx, group, token, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UnfinishedTurn(ctx, group); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("UnfinishedTurn after finishing = %v, want ErrNotFound", err)
	}
}

func TestAsksAreCountedPerUserAndStartOverInTheNextClockHour(t *testing.T) {
	store := NewAskCounter(newPlatformDatabase(t))
	ctx := context.Background()
	hour := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		user  string
		after time.Duration
		want  int64
	}{
		{"alice", 10 * time.Minute, 1},
		{"alice", 59 * time.Minute, 2},
		{"bob", 30 * time.Minute, 1},
		{"alice", 60 * time.Minute, 1},
		{"alice", 61 * time.Minute, 2},
	} {
		if n, err := store.RecordAsk(ctx, c.user, hour.Add(c.after)); err != nil || n != c.want {
			t.Fatalf("RecordAsk(%s, 09:00 + %v) = %d, %v, want %d", c.user, c.after, n, err, c.want)
		}
	}
}
