package anthropic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const userAgent = "Mozilla/5.0 (compatible; relay-test)"

const messageStart = `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"cache_read_input_tokens":200,"cache_creation_input_tokens":30,"cache_creation":{"ephemeral_5m_input_tokens":30,"ephemeral_1h_input_tokens":0},"output_tokens":1}}}`

const messageEnd = `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`

func events(data ...string) string {
	var b strings.Builder
	for _, e := range data {
		var head struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(e), &head)
		b.WriteString("event: " + head.Type + "\ndata: " + e + "\n\n")
	}
	return b.String()
}

type captured struct {
	header http.Header
	path   string
	body   map[string]any
}

func fakeServer(t *testing.T, status int, response string) (*httptest.Server, *captured) {
	t.Helper()
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &c.body)
		c.header, c.path = r.Header.Clone(), r.URL.Path
		if status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Should-Retry", "false")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, response)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, response)
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func blockTypes(t *testing.T, message any) []string {
	t.Helper()
	var types []string
	for _, block := range message.(map[string]any)["content"].([]any) {
		types = append(types, block.(map[string]any)["type"].(string))
	}
	return types
}

func TestRequestCachesThePrefixAndReplaysThinkingOnlyWhereAllowed(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(messageStart, messageEnd, `{"type":"message_stop"}`))
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key-from-database"},
		Model:     "claude-test",
		Effort:    agent.EffortHigh,
		System:    []string{"平台", "人设"},
		MaxTokens: 100,
		CacheKey:  "cache-key",
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "摘要"}, {Text: "问题一"}}},
			{Reply: &agent.Reply{Protocol: agent.Anthropic, Raw: []byte(`[{"type":"thinking","thinking":"","signature":"old"},{"type":"text","text":"答一"}]`)}, StripThinking: true},
			{User: []agent.Part{{Text: "问题二"}}},
			{Reply: &agent.Reply{Protocol: agent.Anthropic, Raw: []byte(`[{"type":"thinking","thinking":"","signature":"keep"},{"type":"text","text":"答二"}]`)}},
			{User: []agent.Part{{Text: "问题三"}}},
			{Reply: &agent.Reply{Protocol: agent.OpenAI, Raw: []byte(`[{"type":"reasoning"}]`), Text: "答三"}, TextOnly: true},
			{User: []agent.Part{{Text: "问题四"}}},
		},
	}

	if _, err := New(userAgent).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	if got.path != "/v1/messages" || got.header.Get("X-Api-Key") != "key-from-database" {
		t.Fatalf("path %q, key %q", got.path, got.header.Get("X-Api-Key"))
	}
	system := got.body["system"].([]any)
	if _, ok := system[1].(map[string]any)["cache_control"]; !ok {
		t.Fatal("the last system block is not marked for caching")
	}
	if _, ok := got.body["cache_control"]; !ok {
		t.Fatal("the request has no top-level cache_control")
	}
	if got.body["metadata"].(map[string]any)["user_id"] != "cache-key" {
		t.Fatalf("metadata = %v", got.body["metadata"])
	}
	if got.body["output_config"].(map[string]any)["effort"] != "high" {
		t.Fatalf("output_config = %v", got.body["output_config"])
	}
	messages := got.body["messages"].([]any)
	if len(messages) != 7 {
		t.Fatalf("got %d messages", len(messages))
	}
	if types := blockTypes(t, messages[0]); !slices.Equal(types, []string{"text", "text"}) {
		t.Fatalf("first user message blocks = %v", types)
	}
	if types := blockTypes(t, messages[1]); !slices.Equal(types, []string{"text"}) {
		t.Fatalf("kept reply blocks = %v, want thinking removed", types)
	}
	if types := blockTypes(t, messages[3]); !slices.Equal(types, []string{"thinking", "text"}) {
		t.Fatalf("replayed reply blocks = %v", types)
	}
	if sig := messages[3].(map[string]any)["content"].([]any)[0].(map[string]any)["signature"]; sig != "keep" {
		t.Fatalf("signature = %v", sig)
	}
	third := messages[5].(map[string]any)["content"].([]any)[0].(map[string]any)
	if third["type"] != "text" || third["text"] != "答三" {
		t.Fatalf("reply from the other protocol = %v", third)
	}
}

func TestBlankTextBlocksAreNotReplayed(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(messageStart, messageEnd, `{"type":"message_stop"}`))
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "claude-test",
		MaxTokens: 100,
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "问题"}}},
			{Reply: &agent.Reply{Protocol: agent.Anthropic, Raw: []byte(`[{"type":"thinking","thinking":"","signature":"s"},{"type":"text","text":" \n"},{"type":"future_block","text":{"opaque":true}},{"type":"text","text":"答"}]`), Text: "答"}},
			{User: []agent.Part{{Text: "下一个问题"}}},
		},
	}

	if _, err := New(userAgent).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	messages := got.body["messages"].([]any)
	if types := blockTypes(t, messages[1]); !slices.Equal(types, []string{"thinking", "future_block", "text"}) {
		t.Fatalf("reply was sent as %v, want only the blank text block removed", types)
	}
}

func TestStreamedReplyIsAssembledWithItsRawContentAndUsage(t *testing.T) {
	answer := []string{
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"你"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"好"}}`,
		`{"type":"content_block_stop","index":1}`,
		messageEnd,
		`{"type":"message_stop"}`,
	}
	cases := []struct {
		name    string
		stream  string
		wantRaw string
	}{
		{
			name: "thinking and text",
			stream: events(append([]string{
				messageStart,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"想一想"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-1"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
			}, answer...)...),
			wantRaw: `[{"type":"thinking","thinking":"想一想","signature":"sig-1"},{"type":"text","text":"你好"}]`,
		},
		{
			name: "events, blocks and fields the adapter only stores",
			stream: events(messageStart, `{"type":"ping"}`) + "event: ping\ndata:\n\n" + events(append([]string{
				`{"type":"future_event","index":"opaque","delta":7}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"future_block","payload":{"opaque":[1,2]}}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":"","future_field":{"opaque":true}}}`,
			}, answer...)...),
			wantRaw: `[{"type":"future_block","payload":{"opaque":[1,2]}},{"type":"text","text":"你好","future_field":{"opaque":true}}]`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := fakeServer(t, http.StatusOK, c.stream)
			resp, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "m",
				System:    []string{"平台"},
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if resp.Text != "你好" || resp.StopReason != agent.StopEnd {
				t.Fatalf("text %q, stop %q", resp.Text, resp.StopReason)
			}
			var raw, wantRaw any
			_ = json.Unmarshal(resp.Raw, &raw)
			_ = json.Unmarshal([]byte(c.wantRaw), &wantRaw)
			if !reflect.DeepEqual(raw, wantRaw) {
				t.Fatalf("raw = %s", resp.Raw)
			}
			if want := (agent.Usage{Input: 10, Output: 5, CacheRead: 200, CacheWrite: 30}); resp.Usage != want || resp.UsageIncomplete {
				t.Fatalf("usage = %+v, incomplete %v, want %+v, complete", resp.Usage, resp.UsageIncomplete, want)
			}
		})
	}
}

func TestDeltasTheAdapterCannotBuildFailTheCall(t *testing.T) {
	cases := []struct {
		name  string
		block string
		delta string
	}{
		{"unknown delta", `{"type":"text","text":""}`, `{"type":"future_delta","text":"你好"}`},
		{"delta on a block that does not take it", `{"type":"redacted_thinking","data":"opaque"}`, `{"type":"text_delta","text":"你好"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := fakeServer(t, http.StatusOK, events(
				messageStart,
				`{"type":"content_block_start","index":0,"content_block":`+c.block+`}`,
				`{"type":"content_block_delta","index":0,"delta":`+c.delta+`}`,
				`{"type":"content_block_stop","index":0}`,
				messageEnd,
				`{"type":"message_stop"}`,
			))
			resp, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "m",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err == nil {
				t.Fatalf("got no error, raw %s", resp.Raw)
			}
		})
	}
}

func TestStreamEndingBeforeMessageStopIsAFailureThatKeepsTheUsageAndMarksItIncomplete(t *testing.T) {
	srv, _ := fakeServer(t, http.StatusOK, events(
		messageStart,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"半截"}}`,
		messageEnd,
	))
	resp, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "m",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
	})
	if err == nil {
		t.Fatalf("got no error, text %q", resp.Text)
	}
	if want := (agent.Usage{Input: 10, Output: 5, CacheRead: 200, CacheWrite: 30}); resp.Usage != want || !resp.UsageIncomplete {
		t.Fatalf("usage = %+v, incomplete %v, want %+v, incomplete", resp.Usage, resp.UsageIncomplete, want)
	}
}

func TestAReplyStoppingWithoutAnOutputCountInAMessageDeltaKeepsTheStartUsageAndMarksItIncomplete(t *testing.T) {
	reply := []string{
		messageStart,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"你好"}}`,
		`{"type":"content_block_stop","index":0}`,
	}
	cases := []struct {
		name   string
		events []string
	}{
		{"no message_delta", append(slices.Clone(reply), `{"type":"message_stop"}`)},
		{"a message_delta without usage", append(slices.Clone(reply), `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null}}`, `{"type":"message_stop"}`)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := fakeServer(t, http.StatusOK, events(c.events...))
			resp, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "m",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if want := (agent.Usage{Input: 10, Output: 1, CacheRead: 200, CacheWrite: 30}); resp.Usage != want || !resp.UsageIncomplete {
				t.Fatalf("usage = %+v, incomplete %v, want %+v, incomplete", resp.Usage, resp.UsageIncomplete, want)
			}
		})
	}
}

// cutServer 写完 stream 以后不结束响应就关掉连接，客户端读到 unexpected EOF，和真实的断流一样。
func cutServer(t *testing.T, stream string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stream)
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestAConnectionCutAfterTheStreamStartedMarksTheUsageIncompleteButARefusedRequestDoesNot(t *testing.T) {
	refused, _ := fakeServer(t, http.StatusTooManyRequests, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`)
	cases := []struct {
		name       string
		base       string
		usage      agent.Usage
		incomplete bool
	}{
		{"cut after message_start", cutServer(t, events(messageStart)), agent.Usage{Input: 10, Output: 1, CacheRead: 200, CacheWrite: 30}, true},
		{"rate limited", refused.URL, agent.Usage{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: c.base, APIKey: "key"},
				Model:     "m",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err == nil {
				t.Fatalf("got no error, text %q", resp.Text)
			}
			if resp.Usage != c.usage || resp.UsageIncomplete != c.incomplete {
				t.Fatalf("usage = %+v, incomplete %v, want %+v, incomplete %v", resp.Usage, resp.UsageIncomplete, c.usage, c.incomplete)
			}
		})
	}
}

func TestPromptTooLongIsReportedAsContextTooLong(t *testing.T) {
	srv, _ := fakeServer(t, http.StatusBadRequest,
		`{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 250000 tokens > 200000 maximum"}}`)
	_, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "m",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
	})
	if !errors.Is(err, port.ErrContextTooLong) {
		t.Fatalf("err = %v, want ErrContextTooLong", err)
	}
}

func TestSpendLimitsAreReportedAsSpendLimitsAndOrdinaryRateLimitsAsRateLimits(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{
			name:   "tier spend limit",
			status: http.StatusTooManyRequests,
			body:   `{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed your organization's monthly usage limit.","details":{"error_code":"enforced_spend_limit_reached"}},"request_id":"req_1"}`,
			want:   port.ErrQuota,
		},
		{
			name:   "credit balance",
			status: http.StatusBadRequest,
			body:   `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."},"request_id":"req_1"}`,
			want:   port.ErrQuota,
		},
		{
			name:   "credit balance in the stream",
			status: http.StatusOK,
			body:   events(messageStart, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."}}`),
			want:   port.ErrQuota,
		},
		{
			name:   "ordinary rate limit",
			status: http.StatusTooManyRequests,
			body:   `{"type":"error","error":{"type":"rate_limit_error","message":"Number of request tokens has exceeded your per-minute rate limit."},"request_id":"req_1"}`,
			want:   port.ErrRateLimited,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := fakeServer(t, tt.status, tt.body)
			_, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "m",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestOverloadsServerErrorsAndBrokenConnectionsAreReportedAsUnavailableButAuthenticationFailuresAreNot(t *testing.T) {
	const overloaded = `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`
	tests := []struct {
		name        string
		status      int
		body        string
		unavailable bool
	}{
		{name: "overloaded in the stream", status: http.StatusOK, body: events(messageStart, overloaded), unavailable: true},
		{name: "bad gateway page of a relay", status: http.StatusBadGateway, body: "<html>502</html>", unavailable: true},
		{name: "stream cut short", status: http.StatusOK, body: events(messageStart), unavailable: true},
		{name: "stream cut inside an event", status: http.StatusOK, body: events(messageStart) + "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_del", unavailable: true},
		{name: "authentication", status: http.StatusUnauthorized, body: `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := fakeServer(t, tt.status, tt.body)
			_, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "m",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err == nil || errors.Is(err, port.ErrUnavailable) != tt.unavailable {
				t.Fatalf("err = %v, want an error that is ErrUnavailable: %v", err, tt.unavailable)
			}
		})
	}
}

func TestAnUnreachableProviderIsReportedAsUnavailable(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	synctest.Test(t, func(t *testing.T) {
		_, err := New(userAgent).Complete(t.Context(), port.LLMRequest{
			Endpoint:  port.Endpoint{BaseURL: closed.URL, APIKey: "key"},
			Model:     "m",
			MaxTokens: 100,
			Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
		})
		if !errors.Is(err, port.ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	})
}

func TestContextWindowExceededIsReportedAsContextTooLongWithTheUsage(t *testing.T) {
	srv, _ := fakeServer(t, http.StatusOK, events(
		messageStart,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"写到一半"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"model_context_window_exceeded","stop_sequence":null},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`,
	))
	resp, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "m",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
	})
	if !errors.Is(err, port.ErrContextTooLong) {
		t.Fatalf("err = %v, stop %q, want ErrContextTooLong", err, resp.StopReason)
	}
	if want := (agent.Usage{Input: 10, Output: 5, CacheRead: 200, CacheWrite: 30}); resp.Usage != want {
		t.Fatalf("usage = %+v, want %+v", resp.Usage, want)
	}
}

func TestStreamedToolUseIsReturnedWithItsArgumentsNextToTheThinkingBlock(t *testing.T) {
	stream := events(
		messageStart,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-1"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"我查一下。"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"web_search","input":{}}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":""}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"query\": \"上海"}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"天气\"}"}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_2","name":"clock","input":{}}}`,
		`{"type":"content_block_stop","index":3}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":9}}`,
		`{"type":"message_stop"}`,
	)
	srv, _ := fakeServer(t, http.StatusOK, stream)

	resp, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "m",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "上海天气"}}}},
	})

	if err != nil {
		t.Fatal(err)
	}
	if resp.StopReason != agent.StopToolUse || resp.Text != "我查一下。" || len(resp.Uses) != 2 {
		t.Fatalf("stop %q, text %q, uses %+v", resp.StopReason, resp.Text, resp.Uses)
	}
	if u := resp.Uses[0]; u.ID != "toolu_1" || u.Name != "web_search" || string(u.Args) != `{"query": "上海天气"}` {
		t.Fatalf("first tool call = %+v, args %s", u, u.Args)
	}
	if u := resp.Uses[1]; u.ID != "toolu_2" || u.Name != "clock" || string(u.Args) != `{}` {
		t.Fatalf("tool call without arguments = %+v, args %s", u, u.Args)
	}
	var raw, wantRaw any
	_ = json.Unmarshal(resp.Raw, &raw)
	_ = json.Unmarshal([]byte(`[{"type":"thinking","thinking":"","signature":"sig-1"},{"type":"text","text":"我查一下。"},{"type":"tool_use","id":"toolu_1","name":"web_search","input":{"query":"上海天气"}},{"type":"tool_use","id":"toolu_2","name":"clock","input":{}}]`), &wantRaw)
	if !reflect.DeepEqual(raw, wantRaw) {
		t.Fatalf("raw = %s", resp.Raw)
	}
}

func TestAnInvalidRequestIsReportedAsRejectedButAnAuthenticationFailureIsNot(t *testing.T) {
	const invalid = `{"type":"error","error":{"type":"invalid_request_error","message":"Could not process image"}}`
	tests := []struct {
		name     string
		status   int
		body     string
		rejected bool
	}{
		{"invalid request", http.StatusBadRequest, invalid, true},
		{"invalid request in the stream", http.StatusOK, events(messageStart, invalid), true},
		{"relay without an endpoint that takes images", http.StatusNotFound, `{"error":{"message":"No endpoints found that support image input","code":404}}`, true},
		{"unprocessable request", http.StatusUnprocessableEntity, `{"error":{"message":"invalid content type"}}`, true},
		{"unknown model", http.StatusNotFound, `{"type":"error","error":{"type":"not_found_error","message":"model: m"}}`, false},
		{"authentication", http.StatusUnauthorized, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := fakeServer(t, tt.status, tt.body)
			_, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "m",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err == nil || errors.Is(err, port.ErrRejected) != tt.rejected {
				t.Fatalf("err = %v, want an error that is ErrRejected: %v", err, tt.rejected)
			}
		})
	}
}

func TestAToolCallCutOffByTheOutputLimitKeepsTheReplyWithEmptyArgumentsThatCanBeReplayed(t *testing.T) {
	srv, _ := fakeServer(t, http.StatusOK, events(
		messageStart,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"我查一下。"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"web_search","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"query\": \"上海"}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"max_tokens","stop_sequence":null},"usage":{"output_tokens":100}}`,
		`{"type":"message_stop"}`,
	))

	resp, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "m",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "上海天气"}}}},
	})

	if err != nil {
		t.Fatal(err)
	}
	if resp.StopReason != agent.StopMaxTokens || resp.Text != "我查一下。" || len(resp.Uses) != 1 || string(resp.Uses[0].Args) != `{}` {
		t.Fatalf("stop %q, text %q, uses %+v", resp.StopReason, resp.Text, resp.Uses)
	}
	var raw, wantRaw any
	_ = json.Unmarshal(resp.Raw, &raw)
	_ = json.Unmarshal([]byte(`[{"type":"text","text":"我查一下。"},{"type":"tool_use","id":"toolu_1","name":"web_search","input":{}}]`), &wantRaw)
	if !reflect.DeepEqual(raw, wantRaw) {
		t.Fatalf("raw = %s", resp.Raw)
	}
}

func TestRequestDeclaresToolsAndSendsResultsBackAfterTheReplayedToolUseAndItsThinking(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(messageStart, messageEnd, `{"type":"message_stop"}`))
	call := []byte(`[{"type":"thinking","thinking":"","signature":"sig-1"},{"type":"tool_use","id":"toolu_1","name":"web_search","input":{"query":"上海天气"}},{"type":"tool_use","id":"toolu_2","name":"clock","input":{}}]`)
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "claude-test",
		MaxTokens: 100,
		Tools: []agent.ToolDecl{
			{Name: "clock", Description: "查时间", Params: []plugin.Param{{Name: "timezone", Description: "时区", Type: plugin.ParamString}}},
			{Name: "web_search", Description: "搜索", Params: []plugin.Param{
				{Name: "query", Description: "要搜的内容", Type: plugin.ParamString, Required: true},
				{Name: "time_range", Description: "时间范围", Type: plugin.ParamString, Enum: []string{"day", "week"}},
				{Name: "max_results", Description: "条数", Type: plugin.ParamInteger},
			}},
		},
		ForbidToolCalls: true,
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "上海天气"}}},
			{Reply: &agent.Reply{Protocol: agent.Anthropic, Raw: call}},
			{Results: []agent.ToolResult{
				{UseID: "toolu_1", Name: "web_search", Text: "晴，25 度"},
				{UseID: "toolu_2", Name: "clock", Text: "工具 clock 出错了。", Error: true},
			}},
		},
	}

	if _, err := New(userAgent).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	tools, _ := got.body["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("tools = %v, want the two declared tools", got.body["tools"])
	}
	search := tools[1].(map[string]any)
	schema := search["input_schema"].(map[string]any)
	properties := schema["properties"].(map[string]any)
	if search["name"] != "web_search" || search["description"] != "搜索" || schema["type"] != "object" || len(properties) != 3 {
		t.Fatalf("web_search = %v", search)
	}
	if !reflect.DeepEqual(schema["required"], []any{"query"}) {
		t.Fatalf("required = %v, want only query", schema["required"])
	}
	if r := properties["time_range"].(map[string]any); r["type"] != "string" || !reflect.DeepEqual(r["enum"], []any{"day", "week"}) || r["description"] != "时间范围" {
		t.Fatalf("time_range = %v", r)
	}
	if properties["max_results"].(map[string]any)["type"] != "integer" {
		t.Fatalf("max_results = %v", properties["max_results"])
	}
	if choice := got.body["tool_choice"].(map[string]any); choice["type"] != "none" {
		t.Fatalf("tool_choice = %v, want none", choice)
	}
	messages := got.body["messages"].([]any)
	if types := blockTypes(t, messages[1]); !slices.Equal(types, []string{"thinking", "tool_use", "tool_use"}) {
		t.Fatalf("replayed reply blocks = %v, want the thinking block kept before the tool calls", types)
	}
	if sig := messages[1].(map[string]any)["content"].([]any)[0].(map[string]any)["signature"]; sig != "sig-1" {
		t.Fatalf("signature = %v", sig)
	}
	results := messages[2].(map[string]any)
	if results["role"] != "user" {
		t.Fatalf("results are sent as %v", results["role"])
	}
	want := []any{
		map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": "晴，25 度"},
		map[string]any{"type": "tool_result", "tool_use_id": "toolu_2", "content": "工具 clock 出错了。", "is_error": true},
	}
	if !reflect.DeepEqual(results["content"], want) {
		t.Fatalf("tool results = %v", results["content"])
	}
}

func TestLoadedToolsAreReferencedOnlyWhileTheyAreStillDeclaredSoTheRequestIsNotRejected(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(messageStart, messageEnd, `{"type":"message_stop"}`))
	call := []byte(`[{"type":"tool_use","id":"toolu_1","name":"load_tools","input":{"group":"dice"}},{"type":"tool_use","id":"toolu_2","name":"load_tools","input":{"group":"reminder"}}]`)

	_, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "m",
		MaxTokens: 100,
		Tools:     []agent.ToolDecl{{Name: "clock", Description: "查时间"}, {Name: "dice_roll", Description: "掷骰子", Deferred: true}},
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "掷个骰子"}}},
			{Reply: &agent.Reply{Protocol: agent.Anthropic, Raw: call}},
			{Results: []agent.ToolResult{
				{UseID: "toolu_1", Name: "load_tools", Text: "加载好了", Loads: []string{"dice_roll", "dice_removed"}},
				{UseID: "toolu_2", Name: "load_tools", Text: "加载好了", Loads: []string{"set_reminder"}},
			}},
		},
	})

	if err != nil {
		t.Fatal(err)
	}
	tools := got.body["tools"].([]any)
	if _, ok := tools[0].(map[string]any)["defer_loading"]; ok || tools[1].(map[string]any)["defer_loading"] != true {
		t.Fatalf("tools = %v, want only dice_roll deferred", tools)
	}
	want := []any{
		map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": []any{map[string]any{"type": "tool_reference", "tool_name": "dice_roll"}}},
		map[string]any{"type": "tool_result", "tool_use_id": "toolu_2", "content": "加载好了"},
	}
	if results := got.body["messages"].([]any)[2].(map[string]any)["content"]; !reflect.DeepEqual(results, want) {
		t.Fatalf("tool results = %v, want %v", results, want)
	}
}

func TestToolResultsAndTheFollowingUserTextAreSentAsOneUserMessageWithResultsFirst(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(messageStart, messageEnd, `{"type":"message_stop"}`))
	call := []byte(`[{"type":"tool_use","id":"toolu_1","name":"clock","input":{}}]`)

	_, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "m",
		MaxTokens: 100,
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "几点了"}}},
			{Reply: &agent.Reply{Protocol: agent.Anthropic, Raw: call}},
			{Results: []agent.ToolResult{{UseID: "toolu_1", Name: "clock", Text: "12:00"}}},
			{User: []agent.Part{{Text: "谢谢"}}},
		},
	})

	if err != nil {
		t.Fatal(err)
	}
	messages := got.body["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("got %d messages, want the user turn, the tool call and one merged user message", len(messages))
	}
	if types := blockTypes(t, messages[2]); !slices.Equal(types, []string{"tool_result", "text"}) {
		t.Fatalf("merged message blocks = %v, want tool_result before text", types)
	}
}

func TestAnImageGoesBetweenItsTextBlocksAsABase64ImageBlock(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(messageStart, messageEnd, `{"type":"message_stop"}`))
	data := []byte("\x89PNG\r\n\x1a\nimage")
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key-from-database"},
		Model:     "claude-test",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "看图"}, {Image: &agent.Image{Key: "images/k", ContentType: "image/png"}}, {Text: "完"}}}},
		Images:    map[string][]byte{"images/k": data},
	}

	if _, err := New(userAgent).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	content := got.body["messages"].([]any)[0].(map[string]any)["content"]
	want := []any{
		map[string]any{"type": "text", "text": "看图"},
		map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": base64.StdEncoding.EncodeToString(data)}},
		map[string]any{"type": "text", "text": "完"},
	}
	if !reflect.DeepEqual(content, want) {
		t.Fatalf("content = %v, want %v", content, want)
	}
}

func TestListingModelsFromARelayThatIgnoresTheCursorStopsAtTheRepeatedPage(t *testing.T) {
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, `{"data":[{"id":"claude-x"}],"has_more":true,"last_id":"claude-x"}`)
	}))
	defer srv.Close()
	models, err := New(userAgent).ListModels(context.Background(), port.Endpoint{BaseURL: srv.URL, APIKey: "k"})
	if err != nil || len(models) != 1 || models[0].ID != "claude-x" || requests.Load() != 2 {
		t.Fatalf("ListModels = %+v, %v after %d requests, want claude-x once after 2 requests", models, err, requests.Load())
	}
}
