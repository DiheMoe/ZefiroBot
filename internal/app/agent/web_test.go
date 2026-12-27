package agent

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

type fakeWeb struct {
	mu      sync.Mutex
	pages   map[string]port.WebPage
	fetched []string
}

func (w *fakeWeb) Fetch(_ context.Context, link string) (port.WebPage, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fetched = append(w.fetched, link)
	page, ok := w.pages[link]
	if !ok {
		return port.WebPage{}, &port.PageStatusError{Status: 404}
	}
	return page, nil
}

func TestOnlyLinksThatAppearedInTheConversationCanBeFetched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		web := &fakeWeb{pages: map[string]port.WebPage{
			"https://example.com/a": {URL: "https://example.com/a", Title: "第一篇", Text: "第一篇的正文。接着看[第二篇](https://example.com/b)。", FromHTML: true},
			"https://example.com/b": {URL: "https://example.com/b", Title: "第二篇", Text: "第二篇的正文。", FromHTML: true},
		}}
		links := []string{"https://evil.example/?q=聊天里的秘密", "https://example.com/a", "https://example.com/b"}
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if n < len(links) {
				return calls(use(fmt.Sprint("c", n), "web_fetch", fmt.Sprintf(`{"url":%q}`, links[n]))), nil
			}
			return answer("好的", 100), nil
		}}
		deps := testDeps(m, llm, &switches{})
		deps.Pages = web
		s := New(deps)
		submit(t, s, "看看 example.com/a 写了什么", "m1")
		var d deliveries

		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if !slices.Equal(web.fetched, links[1:]) {
			t.Fatalf("fetched %q, want only the link the user gave and the link found on that page", web.fetched)
		}
		refused := lastResults(llm.requests[1])
		if len(refused) != 1 || !refused[0].Error || refused[0].Text != notMentionedText {
			t.Fatalf("result for a link that never appeared = %+v", refused)
		}
		first := lastResults(llm.requests[2])
		if len(first) != 1 || first[0].Error || !strings.Contains(first[0].Text, "第 1/1 页") || !strings.Contains(first[0].Text, "第一篇的正文") {
			t.Fatalf("result for the link the user gave = %+v", first)
		}
		second := lastResults(llm.requests[3])
		if len(second) != 1 || second[0].Error || !strings.Contains(second[0].Text, "第二篇的正文") {
			t.Fatalf("result for the link found on the first page = %+v", second)
		}
	})
}

type blockedWeb struct{}

func (blockedWeb) Fetch(context.Context, string) (port.WebPage, error) {
	return port.WebPage{}, port.ErrBlockedAddress
}

type unexpectedFallback struct{ t *testing.T }

func (e unexpectedFallback) Extract(_ context.Context, _, link string) (string, rules.MicroUSD, error) {
	e.t.Errorf("Extract was called with %q, want a blocked address never to reach the third party", link)
	return "", 0, nil
}

func fetchOnce(t *testing.T, m *fakeStore, deps Deps, userText, link string) (texts []string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if n == 0 {
				return calls(use("c0", "web_fetch", fmt.Sprintf(`{"url":%q}`, link))), nil
			}
			return answer("好的", 100), nil
		}}
		m.llms[rules.Anthropic] = llm
		s := New(deps)
		submit(t, s, userText, "m1")
		var d deliveries
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
		for _, r := range lastResults(llm.requests[1]) {
			texts = append(texts, r.Text)
		}
	})
	return texts
}

func TestBlockedAddressIsNeverSentToTheFallbackReader(t *testing.T) {
	m := newFakeStore()
	deps := testDeps(m, &fakeLLM{}, &switches{})
	deps.Pages, deps.PageFallback, deps.ToolKeys = blockedWeb{}, map[string]port.FallbackPageReader{rules.TavilyService: unexpectedFallback{t}}, toolKeys{rules.WebSearchTool: "search-key"}

	got := fetchOnce(t, m, deps, "读一下 http://192.168.0.1/admin", "http://192.168.0.1/admin")

	if len(got) != 1 || got[0] != blockedText {
		t.Fatalf("results = %q, want the blocked text", got)
	}
}

func TestFragmentIsDroppedBeforeFetching(t *testing.T) {
	web := &fakeWeb{pages: map[string]port.WebPage{"https://example.com/a": {URL: "https://example.com/a", Text: "正文", FromHTML: true}}}
	m := newFakeStore()
	deps := testDeps(m, &fakeLLM{}, &switches{})
	deps.Pages = web

	fetchOnce(t, m, deps, "读一下 example.com/a", "https://example.com/a#聊天里的秘密")

	if !slices.Equal(web.fetched, []string{"https://example.com/a"}) {
		t.Fatalf("fetched %q, want the link without the fragment", web.fetched)
	}
}

type hugeWeb struct{}

func (hugeWeb) Fetch(_ context.Context, link string) (port.WebPage, error) {
	if strings.Contains(link, "/text/") {
		return port.WebPage{URL: link, Title: strings.Repeat("题", 1<<20), Text: strings.Repeat("a", 5<<20), FromHTML: true}, nil
	}
	return port.WebPage{URL: link + "?" + strings.Repeat("q", 1<<20), Text: "正文"}, nil
}

func heapBytes() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestThePageCacheKeepsNoMoreMemoryThanItsLimitWhateverThePagesAre(t *testing.T) {
	deps := testDeps(newFakeStore(), &fakeLLM{}, &switches{})
	deps.Pages = hugeWeb{}
	s := New(deps)
	before := heapBytes()
	for _, kind := range []string{"text", "url"} {
		for i := range cachedPages * 3 / 2 {
			if _, _, failure, err := s.loadPage(t.Context(), group, fmt.Sprintf("https://example.com/%s/%d", kind, i), port.ToolKey{}); err != nil || failure != "" {
				t.Fatalf("loading a page = %v, %q", err, failure)
			}
		}
	}
	retained := heapBytes() - before
	const page = port.PageTextLimit + maxPageTitle + 2*maxCachedURL
	if limit := uint64(cachedPages*page + 4<<20); retained > limit {
		t.Fatalf("the cache keeps %d MiB, want at most %d MiB", retained>>20, limit>>20)
	}
	runtime.KeepAlive(s)
}
