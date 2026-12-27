package google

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

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	userAgent = "Mozilla/5.0 (compatible; relay-test)"
	apiClient = "ZefiroBot/test"
)

type captured struct {
	header http.Header
	path   string
	query  string
	body   map[string]any
}

func fakeServer(t *testing.T, status int, response string) (*httptest.Server, *captured) {
	t.Helper()
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &c.body)
		c.header, c.path, c.query = r.Header.Clone(), r.URL.Path, r.URL.RawQuery
		if status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "0")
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

func events(chunks ...string) string {
	var b strings.Builder
	for _, c := range chunks {
		b.WriteString("data: " + c + "\r\n\r\n")
	}
	return b.String()
}

const finalChunk = `{"candidates":[{"content":{"role":"model","parts":[{"text":"好"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":300,"cachedContentTokenCount":200,"candidatesTokenCount":5,"thoughtsTokenCount":3,"totalTokenCount":308}}`

func TestRequestReplaysThoughtSignaturesOnlyWhereAllowed(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(finalChunk))
	oldSig := base64.StdEncoding.EncodeToString([]byte("old"))
	keepSig := base64.StdEncoding.EncodeToString([]byte("keep"))
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key-from-database"},
		Model:     "gemini-test",
		Effort:    agent.EffortMax,
		System:    []string{"平台", "人设"},
		MaxTokens: 100,
		CacheKey:  "cache-key",
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "摘要"}, {Text: "问题一"}}},
			{Reply: &agent.Reply{Protocol: agent.Google, Raw: []byte(`{"role":"model","parts":[{"text":"想","thought":true,"thoughtSignature":"` + oldSig + `"},{"text":"答一","thoughtSignature":"` + oldSig + `"}]}`)}, StripThinking: true},
			{User: []agent.Part{{Text: "问题二"}}},
			{Reply: &agent.Reply{Protocol: agent.Google, Raw: []byte(`{"role":"model","parts":[{"text":"想","thought":true},{"text":"答二","thoughtSignature":"` + keepSig + `"}]}`)}},
			{User: []agent.Part{{Text: "问题三"}}},
			{Reply: &agent.Reply{Protocol: agent.Anthropic, Text: "答三"}, TextOnly: true},
			{User: []agent.Part{{Text: "问题四"}}},
		},
	}

	if _, err := New(userAgent, apiClient).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	if got.path != "/v1/models/gemini-test:streamGenerateContent" || got.query != "alt=sse" || got.header.Get("X-Goog-Api-Key") != "key-from-database" {
		t.Fatalf("path %q, query %q, key %q", got.path, got.query, got.header.Get("X-Goog-Api-Key"))
	}
	system := got.body["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"]
	if system != "平台\n\n人设" {
		t.Fatalf("system instruction = %q", system)
	}
	cfg := got.body["generationConfig"].(map[string]any)
	if cfg["thinkingConfig"].(map[string]any)["thinkingLevel"] != "XHIGH" {
		t.Fatalf("thinking config = %v, want max sent as XHIGH", cfg["thinkingConfig"])
	}
	contents := got.body["contents"].([]any)
	var roles []string
	for _, c := range contents {
		roles = append(roles, c.(map[string]any)["role"].(string))
	}
	if !slices.Equal(roles, []string{"user", "model", "user", "model", "user", "model", "user"}) {
		t.Fatalf("roles = %v", roles)
	}
	parts := func(i int) []map[string]any {
		var out []map[string]any
		for _, p := range contents[i].(map[string]any)["parts"].([]any) {
			out = append(out, p.(map[string]any))
		}
		return out
	}
	if kept := parts(1); len(kept) != 1 || kept[0]["text"] != "答一" || kept[0]["thoughtSignature"] != nil {
		t.Fatalf("kept reply parts = %v, want the thought and its signature removed", kept)
	}
	if replayed := parts(3); len(replayed) != 2 || replayed[1]["thoughtSignature"] != keepSig {
		t.Fatalf("replayed reply parts = %v", replayed)
	}
	if other := parts(5); len(other) != 1 || other[0]["text"] != "答三" {
		t.Fatalf("reply from the other protocol = %v", other)
	}
}

func TestStreamedReplyIsAssembledWithoutThoughtsAndWithUsage(t *testing.T) {
	sig := base64.StdEncoding.EncodeToString([]byte("sig-1"))
	thought := `{"candidates":[{"content":{"role":"model","parts":[{"text":"想一想","thought":true,"thoughtSignature":"` + sig + `"}]}}]}`
	const unknownPart = `{"text":"你","futurePart":{"opaque":[1,2]}}`
	cases := []struct {
		name    string
		stream  string
		rawPart string
	}{
		{
			name:    "thought and answer",
			stream:  events(thought, `{"candidates":[{"content":{"role":"model","parts":[{"text":"你"}]}}]}`, finalChunk),
			rawPart: sig,
		},
		{
			name:    "fields the adapter does not read",
			stream:  events(thought, `{"candidates":[{"content":{"role":"model","parts":[`+unknownPart+`]},"safetyRatings":"opaque","citationMetadata":5}],"modelVersion":7,"usageMetadata":{"promptTokensDetails":"opaque"}}`, finalChunk),
			rawPart: unknownPart,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := fakeServer(t, http.StatusOK, c.stream)
			resp, err := New(userAgent, apiClient).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "gemini-test",
				System:    []string{"平台"},
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if resp.Text != "你好" || resp.StopReason != agent.StopEnd || !strings.Contains(string(resp.Raw), c.rawPart) {
				t.Fatalf("text %q, stop %q, raw %s", resp.Text, resp.StopReason, resp.Raw)
			}
			if want := (agent.Usage{Input: 100, Output: 8, CacheRead: 200}); resp.Usage != want || resp.UsageIncomplete {
				t.Fatalf("usage = %+v, incomplete %v, want %+v, complete", resp.Usage, resp.UsageIncomplete, want)
			}
		})
	}
}

func TestTooManyInputTokensIsReportedAsContextTooLong(t *testing.T) {
	const tooLong = `{"error":{"code":400,"message":"The input token count (300000) exceeds the maximum number of tokens allowed (200000).","status":"INVALID_ARGUMENT"}}`
	cases := []struct {
		name string
		body string
	}{
		{"object", tooLong},
		{"array of one object", "[" + tooLong + "]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := fakeServer(t, http.StatusBadRequest, c.body)
			_, err := New(userAgent, apiClient).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "gemini-test",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if !errors.Is(err, port.ErrContextTooLong) {
				t.Fatalf("err = %v, want ErrContextTooLong", err)
			}
		})
	}
}

func TestSpendCapIsReportedAsASpendLimitAndOtherTooManyRequestsAsARateLimit(t *testing.T) {
	const spendCap = `{"error":{"code":429,"message":"Your project has exceeded its monthly spending cap. Please go to AI Studio to manage your project spend cap.","status":"RESOURCE_EXHAUSTED"}}`
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"spend cap", http.StatusTooManyRequests, spendCap, port.ErrQuota},
		{"spend cap in the stream with a string code", http.StatusOK, events(strings.Replace(spendCap, `"code":429`, `"code":"429"`, 1)), port.ErrQuota},
		{"rate limit", http.StatusTooManyRequests, `{"error":{"code":429,"message":"You exceeded your current quota, please check your plan and billing details.","status":"RESOURCE_EXHAUSTED"}}`, port.ErrRateLimited},
		{"spend cap in the stream without a code", http.StatusOK, events(strings.Replace(spendCap, `"code":429,`, "", 1)), port.ErrQuota},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := fakeServer(t, tt.status, tt.body)
			_, err := New(userAgent, apiClient).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "gemini-test",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestAnOverloadInTheStreamAndACutInsideAChunkAreReportedAsUnavailable(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"overloaded in the stream", events(`{"error":{"code":503,"message":"The model is overloaded. Please try again later.","status":"UNAVAILABLE"}}`)},
		{"stream cut inside a chunk", "data: " + `{"candidates":[{"content":{"role":"model","parts":[{"text":"半`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := fakeServer(t, http.StatusOK, tt.body)
			_, err := New(userAgent, apiClient).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "gemini-test",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if !errors.Is(err, port.ErrUnavailable) {
				t.Fatalf("err = %v, want ErrUnavailable", err)
			}
		})
	}
}

func TestAnInvalidArgumentIsReportedAsRejectedButAnUnsupportedLocationIsNot(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		body     string
		rejected bool
	}{
		{"invalid argument", http.StatusBadRequest, `{"error":{"code":400,"message":"Unable to process input image.","status":"INVALID_ARGUMENT"}}`, true},
		{"images not supported", http.StatusNotFound, `{"error":{"code":404,"message":"No endpoints found that support image input","status":"NOT_FOUND"}}`, true},
		{"unsupported location", http.StatusBadRequest, `{"error":{"code":400,"message":"User location is not supported for the API use.","status":"FAILED_PRECONDITION"}}`, false},
		{"invalid key", http.StatusBadRequest, `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"API_KEY_INVALID","domain":"googleapis.com"}]}}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := fakeServer(t, tt.status, tt.body)
			_, err := New(userAgent, apiClient).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "gemini-test",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err == nil || errors.Is(err, port.ErrRejected) != tt.rejected {
				t.Fatalf("err = %v, want an error that is ErrRejected: %v", err, tt.rejected)
			}
		})
	}
}

func TestStreamBreakingOffIsAFailureThatKeepsTheUsageAndMarksItIncompleteWithoutAFinishReason(t *testing.T) {
	partial := events(
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"半"}]}}],"usageMetadata":{"promptTokenCount":300,"cachedContentTokenCount":200,"candidatesTokenCount":1}}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"截"}]}}]}`,
	)
	cases := []struct {
		name       string
		stream     string
		usage      agent.Usage
		incomplete bool
	}{
		{"ending without a finish reason", partial, agent.Usage{Input: 100, Output: 1, CacheRead: 200}, true},
		{"cut in an event after the finish reason", partial + events(finalChunk) + `data: {"candidates":[`, agent.Usage{Input: 100, Output: 8, CacheRead: 200}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := fakeServer(t, http.StatusOK, c.stream)
			resp, err := New(userAgent, apiClient).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "gemini-test",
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

func TestAFinishChunkWithoutUsageMarksTheUsageIncomplete(t *testing.T) {
	const finish = `{"candidates":[{"content":{"role":"model","parts":[{"text":"好"}]},"finishReason":"STOP"}]}`
	cases := []struct {
		name   string
		stream string
		usage  agent.Usage
	}{
		{"no usage at all", events(finish), agent.Usage{}},
		{"usage only before the finish", events(`{"candidates":[{"content":{"role":"model","parts":[{"text":"你"}]}}],"usageMetadata":{"promptTokenCount":300,"cachedContentTokenCount":200,"candidatesTokenCount":1}}`, finish), agent.Usage{Input: 100, Output: 1, CacheRead: 200}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := fakeServer(t, http.StatusOK, c.stream)
			resp, err := New(userAgent, apiClient).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
				Model:     "gemini-test",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if resp.Usage != c.usage || !resp.UsageIncomplete {
				t.Fatalf("usage = %+v, incomplete %v, want %+v marked incomplete", resp.Usage, resp.UsageIncomplete, c.usage)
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
	refused, _ := fakeServer(t, http.StatusTooManyRequests, `{"error":{"code":429,"message":"You exceeded your current quota, please check your plan and billing details.","status":"RESOURCE_EXHAUSTED"}}`)
	cases := []struct {
		name       string
		base       string
		usage      agent.Usage
		incomplete bool
	}{
		{"cut after the first chunk", cutServer(t, events(`{"candidates":[{"content":{"role":"model","parts":[{"text":"半"}]}}],"usageMetadata":{"promptTokenCount":300,"cachedContentTokenCount":200,"candidatesTokenCount":1}}`)), agent.Usage{Input: 100, Output: 1, CacheRead: 200}, true},
		{"rate limited", refused.URL, agent.Usage{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp, err := New(userAgent, apiClient).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: c.base, APIKey: "key"},
				Model:     "gemini-test",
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

func TestRepliesAreNotReplayedWithEmptyParts(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(finalChunk))
	sig := base64.StdEncoding.EncodeToString([]byte("sig"))
	_, err := New(userAgent, apiClient).Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "gemini-test",
		MaxTokens: 100,
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "问题一"}}},
			{Reply: &agent.Reply{Protocol: agent.Google, Text: "答一", Raw: []byte(`{"role":"model","parts":[{"text":"答一"},{"thoughtSignature":"` + sig + `"}]}`)}, StripThinking: true},
			{User: []agent.Part{{Text: "问题二"}}},
			{Reply: &agent.Reply{Protocol: agent.Google, Text: "答", Raw: []byte(`{"parts":[{"text":"答"},{}],"role":"model"}`)}},
			{User: []agent.Part{{Text: "问题三"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	contents := got.body["contents"].([]any)
	stripped := contents[1].(map[string]any)["parts"].([]any)
	if len(stripped) != 1 || stripped[0].(map[string]any)["text"] != "答一" {
		t.Fatalf("stripped reply parts = %v, want only the answer text", stripped)
	}
	replayed := contents[3].(map[string]any)["parts"].([]any)
	if len(replayed) != 1 || len(replayed[0].(map[string]any)) != 1 || replayed[0].(map[string]any)["text"] != "答" {
		t.Fatalf("replayed reply parts = %v, want only the answer text", replayed)
	}
}

func TestFunctionCallsAreReturnedWithTheirArgumentsAndKeepTheirSignatureInTheRawReply(t *testing.T) {
	sig := base64.StdEncoding.EncodeToString([]byte("sig-call"))
	calls := `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"fc-1","name":"web_search","args":{"query":"上海天气"}},"thoughtSignature":"` + sig + `"},{"functionCall":{"name":"clock"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":300,"cachedContentTokenCount":200,"candidatesTokenCount":5,"thoughtsTokenCount":3,"totalTokenCount":308}}`
	srv, _ := fakeServer(t, http.StatusOK, events(calls))

	resp, err := New(userAgent, apiClient).Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "gemini-test",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "上海天气"}}}},
	})

	if err != nil {
		t.Fatal(err)
	}
	if resp.StopReason != agent.StopEnd || len(resp.Uses) != 2 {
		t.Fatalf("stop %q, uses %+v", resp.StopReason, resp.Uses)
	}
	if u := resp.Uses[0]; u.ID != "fc-1" || u.Name != "web_search" || string(u.Args) != `{"query":"上海天气"}` {
		t.Fatalf("first function call = %+v, args %s", u, u.Args)
	}
	if u := resp.Uses[1]; u.ID != localCallIDPrefix+"1" || u.Name != "clock" || string(u.Args) != `{}` {
		t.Fatalf("function call without an id or arguments = %+v, args %s", u, u.Args)
	}
	if !strings.Contains(string(resp.Raw), sig) {
		t.Fatalf("raw = %s, want the thought signature of the function call", resp.Raw)
	}
}

func TestRequestDeclaresFunctionsAndSendsResponsesBackAfterTheReplayedCallAndItsSignature(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(finalChunk))
	sig := base64.StdEncoding.EncodeToString([]byte("sig-call"))
	call := []byte(`{"role":"model","parts":[{"functionCall":{"id":"fc-1","name":"web_search","args":{"query":"上海天气"}},"thoughtSignature":"` + sig + `"},{"functionCall":{"name":"clock"}}]}`)
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "gemini-test",
		MaxTokens: 100,
		Tools: []agent.ToolDecl{
			{Name: "clock", Description: "查时间"},
			{Name: "web_search", Description: "搜索", Params: []plugin.Param{
				{Name: "query", Description: "要搜的内容", Type: plugin.ParamString, Required: true},
				{Name: "time_range", Description: "时间范围", Type: plugin.ParamString, Enum: []string{"day", "week"}},
				{Name: "max_results", Description: "条数", Type: plugin.ParamInteger},
			}},
		},
		ForbidToolCalls: true,
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "上海天气"}}},
			{Reply: &agent.Reply{Protocol: agent.Google, Raw: call}},
			{Results: []agent.ToolResult{
				{UseID: "fc-1", Name: "web_search", Text: "晴，25 度"},
				{UseID: localCallIDPrefix + "1", Name: "clock", Text: "工具 clock 出错了。", Error: true},
			}},
		},
	}

	if _, err := New(userAgent, apiClient).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	sets, _ := got.body["tools"].([]any)
	if len(sets) != 1 {
		t.Fatalf("tools = %v, want one set of function declarations", got.body["tools"])
	}
	decls := sets[0].(map[string]any)["functionDeclarations"].([]any)
	if len(decls) != 2 {
		t.Fatalf("function declarations = %v", decls)
	}
	if _, ok := decls[0].(map[string]any)["parameters"]; ok {
		t.Fatalf("a function without parameters = %v, want no parameters field", decls[0])
	}
	search := decls[1].(map[string]any)
	params := search["parameters"].(map[string]any)
	properties := params["properties"].(map[string]any)
	if search["name"] != "web_search" || search["description"] != "搜索" || params["type"] != "OBJECT" || len(properties) != 3 {
		t.Fatalf("web_search = %v", search)
	}
	if !reflect.DeepEqual(params["required"], []any{"query"}) {
		t.Fatalf("required = %v, want only query", params["required"])
	}
	if r := properties["time_range"].(map[string]any); r["type"] != "STRING" || !reflect.DeepEqual(r["enum"], []any{"day", "week"}) {
		t.Fatalf("time_range = %v", r)
	}
	if properties["max_results"].(map[string]any)["type"] != "INTEGER" {
		t.Fatalf("max_results = %v", properties["max_results"])
	}
	mode := got.body["toolConfig"].(map[string]any)["functionCallingConfig"].(map[string]any)["mode"]
	if mode != "NONE" {
		t.Fatalf("function calling mode = %v, want NONE", mode)
	}
	contents := got.body["contents"].([]any)
	replayed := contents[1].(map[string]any)["parts"].([]any)
	if len(replayed) != 2 || replayed[0].(map[string]any)["thoughtSignature"] != sig {
		t.Fatalf("replayed function calls = %v, want the signature kept on the first call", replayed)
	}
	responses := contents[2].(map[string]any)
	if responses["role"] != "user" {
		t.Fatalf("function responses are sent as %v", responses["role"])
	}
	want := []any{
		map[string]any{"functionResponse": map[string]any{"id": "fc-1", "name": "web_search", "response": map[string]any{"output": "晴，25 度"}}},
		map[string]any{"functionResponse": map[string]any{"name": "clock", "response": map[string]any{"error": "工具 clock 出错了。"}}},
	}
	if !reflect.DeepEqual(responses["parts"], want) {
		t.Fatalf("function responses = %v", responses["parts"])
	}
}

func TestFunctionCallKeepsItsSignatureWhenThinkingIsStripped(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(finalChunk))
	sig := base64.StdEncoding.EncodeToString([]byte("sig-call"))
	call := []byte(`{"role":"model","parts":[{"text":"想","thought":true,"thoughtSignature":"` + sig + `"},{"functionCall":{"id":"fc-1","name":"clock","args":{}},"thoughtSignature":"` + sig + `"}]}`)
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key"},
		Model:     "gemini-test",
		MaxTokens: 100,
		Tools:     []agent.ToolDecl{{Name: "clock", Description: "查时间"}},
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "几点了"}}},
			{Reply: &agent.Reply{Protocol: agent.Google, Raw: call}, StripThinking: true},
			{Results: []agent.ToolResult{{UseID: "fc-1", Name: "clock", Text: "12:00"}}},
		},
	}

	if _, err := New(userAgent, apiClient).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	replayed := got.body["contents"].([]any)[1].(map[string]any)["parts"].([]any)
	if len(replayed) != 1 || replayed[0].(map[string]any)["functionCall"] == nil || replayed[0].(map[string]any)["thoughtSignature"] != sig {
		t.Fatalf("replayed parts = %v, want the thought dropped and the function call sent with its signature", replayed)
	}
}

func TestAnImageGoesBetweenItsTextPartsAsInlineData(t *testing.T) {
	srv, got := fakeServer(t, http.StatusOK, events(finalChunk))
	data := []byte("\x89PNG\r\n\x1a\nimage")
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: srv.URL, APIKey: "key-from-database"},
		Model:     "gemini-test",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "看图"}, {Image: &agent.Image{Key: "images/k", ContentType: "image/png"}}, {Text: "完"}}}},
		Images:    map[string][]byte{"images/k": data},
	}

	if _, err := New(userAgent, apiClient).Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	parts := got.body["contents"].([]any)[0].(map[string]any)["parts"]
	want := []any{
		map[string]any{"text": "看图"},
		map[string]any{"inlineData": map[string]any{"mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(data)}},
		map[string]any{"text": "完"},
	}
	if !reflect.DeepEqual(parts, want) {
		t.Fatalf("parts = %v, want %v", parts, want)
	}
}

func TestListingModelsFromARelayThatIgnoresThePageTokenStopsAtTheRepeatedPage(t *testing.T) {
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, `{"models":[{"name":"models/gemini-x","supportedGenerationMethods":["generateContent"]}],"nextPageToken":"t1"}`)
	}))
	defer srv.Close()
	models, err := New(userAgent, apiClient).ListModels(context.Background(), port.Endpoint{BaseURL: srv.URL, APIKey: "k"})
	if err != nil || len(models) != 1 || models[0].ID != "gemini-x" || requests.Load() != 2 {
		t.Fatalf("ListModels = %+v, %v after %d requests, want gemini-x once after 2 requests", models, err, requests.Load())
	}
}
