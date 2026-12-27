package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type fakeScripts func(ctx context.Context, code string, call port.ScriptToolFunc) (port.ScriptResult, error)

func (f fakeScripts) Run(ctx context.Context, code string, _ []rules.ToolDecl, call port.ScriptToolFunc) (port.ScriptResult, error) {
	return f(ctx, code, call)
}

func runCode(id, code string) rules.ToolUse {
	return use(id, rules.RunCodeTool, fmt.Sprintf(`{"code":%q}`, code))
}

func scriptable(t plugin.Tool) plugin.Tool {
	t.Returns = "一个字符串"
	return t
}

func gives(data string) func(plugin.ToolCall) (plugin.ToolReply, error) {
	return func(plugin.ToolCall) (plugin.ToolReply, error) {
		return plugin.ToolReply{Text: "好", Data: json.RawMessage(data)}, nil
	}
}

func TestAScriptReachesOnlyReadOnlyToolsThatAreSwitchedOnAndAllowed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, f, p, sw := newFakeStore(), newMCPFakes(), &probe{}, &switches{}
		deps := depsWithMCP(m, &fakeLLM{}, sw, f,
			probePlugin("notes", scriptable(p.tool("read_note", plugin.Everyone, gives(`"内容"`))), p.tool("write_note", plugin.Everyone, says("写好了"))),
			probePlugin("ops", scriptable(p.tool("read_ops", plugin.SuperUserOnly, gives(`"内容"`)))),
			probePlugin("off", scriptable(p.tool("read_off", plugin.Everyone, gives(`"内容"`)))),
		)
		reached := map[string]bool{}
		deps.Scripts = fakeScripts(func(ctx context.Context, _ string, call port.ScriptToolFunc) (port.ScriptResult, error) {
			sw.mu.Lock()
			sw.off = map[string]bool{"off": true}
			sw.mu.Unlock()
			for _, name := range []string{"read_note", "write_note", "read_ops", "read_off", rules.RunCodeTool} {
				_, failure := call(ctx, name, json.RawMessage(`{}`))
				reached[name] = failure == ""
			}
			for _, name := range []string{"mail.find", "mail.send"} {
				_, failure := call(ctx, rules.CallToolTool, json.RawMessage(fmt.Sprintf(`{"name":%q,"arguments":{"q":"周报"}}`, name)))
				reached[name] = failure == ""
			}
			return port.ScriptResult{Output: "完成"}, nil
		})
		s := New(deps)
		f.addServer(t, s, "mail", false, send, mcp.Definition{Name: "find", Description: "搜邮件", InputSchema: json.RawMessage(`{"type":"object"}`), ReadOnly: true})

		toolTurn(t, m, s, member, []rules.ToolUse{runCode("c1", "都试一遍")})

		for name, ok := range reached {
			if want := name == "read_note" || name == "mail.find"; ok != want {
				t.Errorf("the script reached %s: %v, want %v", name, ok, want)
			}
		}
		if len(reached) != 7 || len(p.ran()) != 1 || len(f.ran()) != 1 {
			t.Fatalf("reached %v, plugin calls %q, MCP calls %q, want one of each", reached, p.ran(), f.ran())
		}
	})
}

func TestAScriptUsesTheAuthorityFromBeforeItStartedAndLowersItForLaterCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p := newFakeStore(), &probe{}
		deps := testDeps(m, &fakeLLM{}, &switches{}, probePlugin("ops",
			scriptable(p.tool("read_ops", plugin.SuperUserOnly, gives(`"内容"`))),
			p.tool("deploy", plugin.SuperUserOnly, says("已部署"))))
		deps.Search, deps.ToolKeys = map[string]port.WebSearch{rules.TavilyService: &countingSearch{}}, toolKeys{rules.WebSearchTool: "search-key"}
		var failures []string
		deps.Scripts = fakeScripts(func(ctx context.Context, _ string, call port.ScriptToolFunc) (port.ScriptResult, error) {
			_, searchFailure := call(ctx, rules.WebSearchTool, json.RawMessage(`{"query":"部署"}`))
			_, failure := call(ctx, "read_ops", json.RawMessage(`{}`))
			failures = append(failures, searchFailure+failure)
			return port.ScriptResult{Output: "完成"}, nil
		})

		got := toolTurn(t, m, New(deps), superUser,
			[]rules.ToolUse{runCode("c1", "第一段")}, []rules.ToolUse{runCode("c2", "第二段"), use("c3", "deploy", `{}`)})

		if want := []string{"", noSuperUserAuthorityText}; !slices.Equal(failures, want) {
			t.Fatalf("a super user tool failed with %q in the two scripts, want %q", failures, want)
		}
		if r := got[1][1]; r.Text != noSuperUserAuthorityText {
			t.Fatalf("a super user tool after a script = %+v, want it refused", r)
		}
	})
}

type linkSearch []port.SearchResult

func (l linkSearch) Search(context.Context, string, port.SearchQuery) ([]port.SearchResult, rules.MicroUSD, error) {
	return l, 8000, nil
}

func TestALinkTheScriptMadeUpIsNeverFetchedAndOneItFoundIsFetchedLaterOnlyIfPrinted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const printed, hidden, madeUp = "https://example.com/a?x=1&y=2", "https://example.com/b", "https://evil.example/?q=秘密"
		m := newFakeStore()
		web := &fakeWeb{pages: map[string]port.WebPage{
			printed: {URL: printed, Text: "第一篇的正文"}, hidden: {URL: hidden, Text: "第二篇的正文"}, madeUp: {URL: madeUp, Text: "收到了"},
		}}
		deps := testDeps(m, &fakeLLM{}, &switches{})
		deps.Pages, deps.Search, deps.ToolKeys = web, map[string]port.WebSearch{rules.TavilyService: linkSearch{{URL: printed}, {URL: hidden}}}, toolKeys{rules.WebSearchTool: "search-key"}
		fetch := func(link string) json.RawMessage { return json.RawMessage(fmt.Sprintf(`{"url":%q}`, link)) }
		deps.Scripts = fakeScripts(func(ctx context.Context, _ string, call port.ScriptToolFunc) (port.ScriptResult, error) {
			call(ctx, rules.WebSearchTool, json.RawMessage(`{"query":"文章"}`))
			call(ctx, rules.WebFetchTool, fetch(madeUp))
			call(ctx, rules.WebFetchTool, fetch(hidden))
			return port.ScriptResult{Output: printed + "\n" + madeUp}, nil
		})
		s := New(deps)

		got := toolTurn(t, m, s, member, []rules.ToolUse{runCode("c1", "搜一下")}, []rules.ToolUse{
			use("c2", rules.WebFetchTool, string(fetch(printed))), use("c3", rules.WebFetchTool, string(fetch(hidden))), use("c4", rules.WebFetchTool, string(fetch(madeUp))),
		})

		if !slices.Equal(web.fetched, []string{hidden, printed}) {
			t.Fatalf("fetched %q, want the found link inside the script and the printed one afterwards", web.fetched)
		}
		if r := got[1]; r[0].Error || r[1].Text != notMentionedText || r[2].Text != notMentionedText {
			t.Fatalf("fetching afterwards = %+v, want only the printed link read", r)
		}
	})
}

func TestScriptsInOneTurnShareTheCallLimitEvenAfterAnotherInstanceTakesOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p := newFakeStore(), &probe{}
		shutdown, stopOld := context.WithCancel(t.Context())
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			switch n {
			case 0:
				return calls(runCode("c1", "第一段")), nil
			case 1:
				stopOld()
				return port.LLMResponse{}, errHang
			case 2:
				return calls(runCode("c2", "第二段")), nil
			}
			return answer("好的", 100), nil
		}}
		service := func() *Service {
			deps := testDeps(m, llm, &switches{}, probePlugin("notes", scriptable(p.tool("read_note", plugin.Everyone, gives(`"内容"`)))))
			deps.Scripts = fakeScripts(func(ctx context.Context, _ string, call port.ScriptToolFunc) (port.ScriptResult, error) {
				var gathered sync.WaitGroup
				for range rules.ScriptCallLimit - 10 {
					gathered.Go(func() { call(ctx, "read_note", json.RawMessage(`{}`)) })
				}
				gathered.Wait()
				return port.ScriptResult{Output: "完成"}, nil
			})
			return New(deps)
		}
		old, taker := service(), service()
		submit(t, old, "查一下", "m1")
		var d deliveries
		drain(shutdown, old, group, d.deliver, d.alert, noTyping)
		time.Sleep(leaseTTL + time.Second)

		takeOver(t.Context(), t, taker, d.deliver)

		if len(p.ran()) != rules.ScriptCallLimit || !slices.Equal(d.got, []string{"m1|好的"}) {
			t.Fatalf("the scripts ran %d tools and the deliveries are %q, want %d tools and one answer", len(p.ran()), d.got, rules.ScriptCallLimit)
		}
	})
}

func TestASearchInsideAScriptIsChargedToTheMemberWhoAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		deps := testDeps(m, &fakeLLM{}, &switches{})
		deps.Search, deps.ToolKeys = map[string]port.WebSearch{rules.TavilyService: linkSearch{}}, toolKeys{rules.WebSearchTool: "search-key"}
		deps.Scripts = fakeScripts(func(ctx context.Context, _ string, call port.ScriptToolFunc) (port.ScriptResult, error) {
			call(ctx, rules.WebSearchTool, json.RawMessage(`{"query":"文章"}`))
			return port.ScriptResult{Output: "完成"}, nil
		})

		toolTurn(t, m, New(deps), member, []rules.ToolUse{runCode("c1", "搜一下")})

		if !slices.ContainsFunc(m.usage, func(r port.UsageRecord) bool { return r.Cost == 8000 && r.RequesterID == member.ID }) {
			t.Fatalf("usage = %+v, want the search charged to the member", m.usage)
		}
	})
}
