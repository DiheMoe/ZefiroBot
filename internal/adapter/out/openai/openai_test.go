package openai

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
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const userAgent = "Mozilla/5.0 (compatible; relay-test)"

const completed = `{"type":"response.completed","sequence_number":3,"response":{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-test","output":[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"enc-1"},{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"你好","annotations":[]}]}],"usage":{"input_tokens":300,"input_tokens_details":{"cached_tokens":200,"cache_write_tokens":40},"output_tokens":7,"output_tokens_details":{"reasoning_tokens":3},"total_tokens":307}}}`

type captured struct {
	header http.Header
	path   string
	body   map[string]any
}

func fakeServer(t *testing.T, status int, body string) (*Client, string, *captured) {
	t.Helper()
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &c.body)
		c.header, c.path = r.Header.Clone(), r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Should-Retry", "false")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return New(userAgent), srv.URL, c
}

func TestRequestKeepsStateClientSideAndReplaysReasoningOnlyWhereAllowed(t *testing.T) {
	client, base, got := fakeServer(t, http.StatusOK, "data: "+completed+"\n\n")
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key-from-database"},
		Model:     "gpt-test",
		Effort:    agent.EffortHigh,
		System:    []string{"平台", "人设"},
		MaxTokens: 100,
		CacheKey:  "cache-key",
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "摘要"}, {Text: "问题一"}}},
			{Reply: &agent.Reply{Protocol: agent.OpenAI, Raw: []byte(`[{"type":"reasoning","id":"rs_0","summary":[],"encrypted_content":"old"},{"type":"message","id":"m0","role":"assistant","status":"completed","content":[{"type":"output_text","text":"答一","annotations":[]}]}]`)}, StripThinking: true},
			{User: []agent.Part{{Text: "问题二"}}},
			{Reply: &agent.Reply{Protocol: agent.OpenAI, Raw: []byte(`[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"keep"},{"type":"message","id":"m1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"答二","annotations":[]}]}]`)}},
			{User: []agent.Part{{Text: "问题三"}}},
			{Reply: &agent.Reply{Protocol: agent.Anthropic, Text: "答三"}, TextOnly: true},
			{User: []agent.Part{{Text: "问题四"}}},
		},
	}

	if _, err := client.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	if got.path != "/v1/responses" || got.header.Get("Authorization") != "Bearer key-from-database" {
		t.Fatalf("path %q, auth %q", got.path, got.header.Get("Authorization"))
	}
	if got.body["store"] != false || got.body["prompt_cache_key"] != "cache-key" {
		t.Fatalf("store %v, cache key %v", got.body["store"], got.body["prompt_cache_key"])
	}
	if first := got.body["input"].([]any)[0].(map[string]any); first["role"] != "developer" || first["content"] != "平台\n\n人设" {
		t.Fatalf("first input item = %v, want the system prompt as a developer message", first)
	}
	if got.body["reasoning"].(map[string]any)["effort"] != "high" {
		t.Fatalf("reasoning = %v", got.body["reasoning"])
	}
	if include := got.body["include"].([]any); len(include) != 1 || include[0] != "reasoning.encrypted_content" {
		t.Fatalf("include = %v", include)
	}
	var types []string
	var encrypted []string
	for _, item := range got.body["input"].([]any) {
		m := item.(map[string]any)
		typ, _ := m["type"].(string)
		if typ == "" {
			typ = "message"
		}
		types = append(types, typ)
		if typ == "reasoning" {
			encrypted = append(encrypted, m["encrypted_content"].(string))
		}
	}
	want := []string{"message", "message", "message", "message", "reasoning", "message", "message", "message", "message"}
	if strings.Join(types, ",") != strings.Join(want, ",") {
		t.Fatalf("input item types = %v, want %v", types, want)
	}
	if len(encrypted) != 1 || encrypted[0] != "keep" {
		t.Fatalf("replayed reasoning = %v, want only the one after the start", encrypted)
	}
}

func TestStreamedResponseIsAssembledWithItsRawItemsAndUsage(t *testing.T) {
	const reasoning = `{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"enc-1"}`
	const unknownItem = `{"type":"future_item","content":"opaque"}`
	const unknownEvent = `{"type":"response.future_event","sequence_number":1,"code":7,"message":{"text":"opaque"},"response":"opaque"}`
	cases := []struct {
		name    string
		stream  string
		rawItem string
	}{
		{name: "reasoning and message", stream: "data: " + completed + "\n\n", rawItem: `"enc-1"`},
		{name: "item the adapter does not read", stream: "data: " + strings.Replace(completed, reasoning, unknownItem, 1) + "\n\n", rawItem: unknownItem},
		{name: "event the adapter does not read", stream: "data: " + unknownEvent + "\n\n" + "data: " + completed + "\n\n", rawItem: `"enc-1"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client, base, _ := fakeServer(t, http.StatusOK, c.stream)
			resp, err := client.Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key"},
				Model:     "gpt-test",
				System:    []string{"平台"},
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if resp.Text != "你好" || resp.StopReason != agent.StopEnd || !strings.Contains(string(resp.Raw), c.rawItem) {
				t.Fatalf("text %q, stop %q, raw %s", resp.Text, resp.StopReason, resp.Raw)
			}
			if want := (agent.Usage{Input: 60, Output: 7, CacheRead: 200, CacheWrite: 40}); resp.Usage != want || resp.UsageIncomplete {
				t.Fatalf("usage = %+v, incomplete %v, want %+v, complete", resp.Usage, resp.UsageIncomplete, want)
			}
		})
	}
}

func TestStreamEndingBeforeTheFinalEventIsAFailureWithIncompleteUsage(t *testing.T) {
	client, base, _ := fakeServer(t, http.StatusOK, "data: "+`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","status":"in_progress","output":[]}}`+"\n\n"+
		"data: "+`{"type":"response.output_text.delta","sequence_number":1,"item_id":"msg_1","output_index":0,"content_index":0,"delta":"半截"}`+"\n\n")
	resp, err := client.Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key"},
		Model:     "gpt-test",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
	})
	if err == nil {
		t.Fatalf("got no error, text %q", resp.Text)
	}
	if !resp.UsageIncomplete {
		t.Fatalf("usage %+v is not marked incomplete", resp.Usage)
	}
}

func TestAFinalEventWithoutUsageMarksTheUsageIncomplete(t *testing.T) {
	cases := []struct {
		name  string
		event string
	}{
		{"incomplete", `{"type":"response.incomplete","response":{"id":"resp_123","object":"response","access_programs":null,"created_at":1740855869,"status":"incomplete","completed_at":null,"error":null,"incomplete_details":{"reason":"max_output_tokens"},"instructions":null,"max_output_tokens":null,"model":"gpt-6.3-astra","output":[],"previous_response_id":null,"reasoning_effort":null,"store":false,"temperature":1,"text":{"format":{"type":"text"}},"tool_choice":"auto","tools":[],"top_p":1,"truncation":"disabled","usage":null,"user":null,"metadata":{},"parallel_tool_calls":true},"sequence_number":1}`},
		{"failed", `{"type":"response.failed","response":{"id":"resp_123","object":"response","access_programs":null,"created_at":1740855869,"status":"failed","completed_at":null,"error":{"code":"server_error","message":"The model failed to generate a response."},"incomplete_details":null,"instructions":null,"max_output_tokens":null,"model":"gpt-6.3-astra","output":[],"previous_response_id":null,"reasoning_effort":null,"store":false,"temperature":1,"text":{"format":{"type":"text"}},"tool_choice":"auto","tools":[],"top_p":1,"truncation":"disabled","usage":null,"user":null,"metadata":{},"parallel_tool_calls":true},"sequence_number":1}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client, base, _ := fakeServer(t, http.StatusOK, "data: "+c.event+"\n\n")
			resp, err := client.Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key"},
				Model:     "gpt-test",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if !resp.UsageIncomplete {
				t.Fatalf("usage %+v is not marked incomplete, err %v", resp.Usage, err)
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
	_, refused, _ := fakeServer(t, http.StatusTooManyRequests, `{"error":{"type":"requests","code":"rate_limit_exceeded","param":null,"message":"slow down"}}`)
	cases := []struct {
		name       string
		base       string
		incomplete bool
	}{
		{"cut after response.created", cutServer(t, "data: "+`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","status":"in_progress","output":[]}}`+"\n\n"), true},
		{"rate limited", refused, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp, err := New(userAgent).Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: c.base + "/v1", APIKey: "key"},
				Model:     "gpt-test",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if err == nil {
				t.Fatalf("got no error, text %q", resp.Text)
			}
			if resp.UsageIncomplete != c.incomplete {
				t.Fatalf("incomplete %v, want %v", resp.UsageIncomplete, c.incomplete)
			}
		})
	}
}

func TestProviderErrorsAreClassifiedByTheirCode(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{
			name:   "http error",
			status: http.StatusBadRequest,
			body:   `{"error":{"type":"invalid_request_error","code":"context_length_exceeded","param":"input","message":"too long"}}`,
			want:   port.ErrContextTooLong,
		},
		{
			name:   "spend limit",
			status: http.StatusTooManyRequests,
			body:   `{"error":{"type":"insufficient_quota","code":"project_spend_limit_exceeded","param":null,"message":"limit reached"}}`,
			want:   port.ErrQuota,
		},
		{
			name:   "a relay that is out of balance",
			status: http.StatusPaymentRequired,
			body:   `{"error":{"message":"Insufficient Balance","type":"unknown_error","param":null,"code":"invalid_request_error"}}`,
			want:   port.ErrQuota,
		},
		{
			name:   "overload in an event",
			status: http.StatusOK,
			body:   "data: " + `{"type":"response.failed","sequence_number":1,"response":{"id":"resp_1","object":"response","created_at":1,"status":"failed","model":"gpt-test","error":{"code":"server_is_overloaded","message":"overloaded"},"output":[]}}` + "\n\n",
			want:   port.ErrUnavailable,
		},
		{
			name:   "images not supported in an event",
			status: http.StatusOK,
			body:   "data: " + `{"type":"error","code":"server_error","message":"image input is not supported","param":null,"sequence_number":1}` + "\n\n",
			want:   port.ErrRejected,
		},
		{
			name:   "ordinary rate limit",
			status: http.StatusTooManyRequests,
			body:   `{"error":{"type":"requests","code":"rate_limit_exceeded","param":null,"message":"slow down"}}`,
			want:   port.ErrRateLimited,
		},
		{
			name:   "failed response",
			status: http.StatusOK,
			body:   "data: " + `{"type":"response.failed","sequence_number":1,"response":{"id":"resp_1","object":"response","created_at":1,"status":"failed","model":"gpt-test","error":{"code":"rate_limit_exceeded","message":"slow down"},"output":[]}}` + "\n\n",
			want:   port.ErrRateLimited,
		},
		{
			name:   "server error in an event without a code",
			status: http.StatusOK,
			body:   "data: " + `{"type":"error","error":{"type":"server_error","message":"oops","code":null,"param":null},"sequence_number":1}` + "\n\n",
			want:   port.ErrUnavailable,
		},
		{
			name:   "rate limit in an event without a code",
			status: http.StatusOK,
			body:   "data: " + `{"error":{"type":"rate_limit_error","message":"slow down"}}` + "\n\n",
			want:   port.ErrRateLimited,
		},
		{
			name:   "rate limit in an event with a status code",
			status: http.StatusOK,
			body:   "data: " + `{"error":{"message":"slow down","code":429}}` + "\n\n",
			want:   port.ErrRateLimited,
		},
		{
			name:   "a relay that is out of balance in an event with a status code",
			status: http.StatusOK,
			body:   "data: " + `{"type":"error","message":"Insufficient credits","code":402}` + "\n\n",
			want:   port.ErrQuota,
		},
		{
			name:   "failed response with an image error",
			status: http.StatusOK,
			body:   "data: " + `{"type":"response.failed","sequence_number":1,"response":{"id":"resp_1","object":"response","created_at":1,"status":"failed","model":"gpt-test","error":{"code":"image_parse_error","message":"bad image"},"output":[]}}` + "\n\n",
			want:   port.ErrRejected,
		},
		{
			name:   "stream cut inside an event",
			status: http.StatusOK,
			body:   "data: " + `{"type":"response.output_text.delta","sequence_number":1,"item_id":"msg_1","output_index":0,"content_index":0,"del`,
			want:   port.ErrUnavailable,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client, base, _ := fakeServer(t, c.status, c.body)
			_, err := client.Complete(context.Background(), port.LLMRequest{
				Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key"},
				Model:     "gpt-test",
				MaxTokens: 100,
				Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
			})
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestAProvidersOwnNumericCodeInAStreamDoesNotSwitchModelsAsIfItWereAServerError(t *testing.T) {
	client, base, _ := fakeServer(t, http.StatusOK, "data: "+`{"error":{"code":"1113","message":"账户已欠费"}}`+"\n\n")
	_, err := client.Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key"},
		Model:     "gpt-test",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
	})
	if err == nil || errors.Is(err, port.ErrUnavailable) {
		t.Fatalf("err = %v, want an error that is not ErrUnavailable", err)
	}
}

func TestAnAuthenticationFailureIsNotReportedAsRejected(t *testing.T) {
	client, base, _ := fakeServer(t, http.StatusUnauthorized, `{"error":{"type":"invalid_request_error","code":"invalid_api_key","param":null,"message":"Incorrect API key provided"}}`)
	_, err := client.Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key"},
		Model:     "gpt-test",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "你好"}}}},
	})
	if err == nil || errors.Is(err, port.ErrRejected) {
		t.Fatalf("err = %v, want an error that is not ErrRejected", err)
	}
}

const calledTools = `{"type":"response.completed","sequence_number":3,"response":{"id":"resp_2","object":"response","created_at":1,"status":"completed","model":"gpt-test","output":[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"enc-1"},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"web_search","arguments":"{\"query\":\"上海天气\",\"time_range\":null}","status":"completed"},{"type":"function_call","id":"fc_2","call_id":"call_2","name":"clock","arguments":"{\"timezone\":","status":"incomplete"}],"usage":{"input_tokens":300,"input_tokens_details":{"cached_tokens":200,"cache_write_tokens":40},"output_tokens":7,"total_tokens":307}}}`

func TestFunctionCallsAreReturnedWithTheirArguments(t *testing.T) {
	client, base, _ := fakeServer(t, http.StatusOK, "data: "+calledTools+"\n\n")

	resp, err := client.Complete(context.Background(), port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key"},
		Model:     "gpt-test",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "上海天气"}}}},
	})

	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Uses) != 2 || resp.Text != "" {
		t.Fatalf("uses %+v, text %q", resp.Uses, resp.Text)
	}
	if u := resp.Uses[0]; u.ID != "call_1" || u.Name != "web_search" || string(u.Args) != `{"query":"上海天气","time_range":null}` {
		t.Fatalf("first function call = %+v, args %s", u, u.Args)
	}
	if u := resp.Uses[1]; u.ID != "call_2" || u.Name != "clock" || string(u.Args) != `{}` {
		t.Fatalf("function call with broken arguments = %+v, args %s, want {}", u, u.Args)
	}
	if !strings.Contains(string(resp.Raw), `"enc-1"`) || !strings.Contains(string(resp.Raw), `"call_1"`) {
		t.Fatalf("raw = %s, want the reasoning item and the function calls", resp.Raw)
	}
}

func TestRequestDeclaresStrictFunctionsAndSendsOutputsBackAfterTheReplayedCallAndItsReasoning(t *testing.T) {
	client, base, got := fakeServer(t, http.StatusOK, "data: "+completed+"\n\n")
	call := []byte(`[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"enc-1"},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"web_search","arguments":"{\"query\":\"上海天气\"}","status":"completed"},{"type":"function_call","id":"fc_2","call_id":"call_2","name":"clock","arguments":"{}","status":"completed"}]`)
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key"},
		Model:     "gpt-test",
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
			{Reply: &agent.Reply{Protocol: agent.OpenAI, Raw: call}},
			{Results: []agent.ToolResult{
				{UseID: "call_1", Name: "web_search", Text: "晴，25 度"},
				{UseID: "call_2", Name: "clock", Text: "工具 clock 出错了。", Error: true},
			}},
		},
	}

	if _, err := client.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	tools, _ := got.body["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("tools = %v, want the two declared tools", got.body["tools"])
	}
	clock := tools[0].(map[string]any)["parameters"].(map[string]any)
	if required, ok := clock["required"].([]any); !ok || len(required) != 0 || clock["additionalProperties"] != false {
		t.Fatalf("a function without parameters = %v, want an empty required list and no additional properties", clock)
	}
	search := tools[1].(map[string]any)
	params := search["parameters"].(map[string]any)
	properties := params["properties"].(map[string]any)
	if search["type"] != "function" || search["name"] != "web_search" || search["strict"] != true || params["additionalProperties"] != false {
		t.Fatalf("web_search = %v", search)
	}
	if !reflect.DeepEqual(params["required"], []any{"query", "time_range", "max_results"}) {
		t.Fatalf("required = %v, want every parameter because strict mode demands it", params["required"])
	}
	if properties["query"].(map[string]any)["type"] != "string" {
		t.Fatalf("query = %v", properties["query"])
	}
	if r := properties["time_range"].(map[string]any); !reflect.DeepEqual(r["type"], []any{"string", "null"}) || !reflect.DeepEqual(r["enum"], []any{"day", "week"}) {
		t.Fatalf("time_range = %v, want a nullable string with its enum", r)
	}
	if r := properties["max_results"].(map[string]any); !reflect.DeepEqual(r["type"], []any{"integer", "null"}) {
		t.Fatalf("max_results = %v, want a nullable integer", r)
	}
	if got.body["tool_choice"] != "none" {
		t.Fatalf("tool_choice = %v, want none", got.body["tool_choice"])
	}
	input := got.body["input"].([]any)
	if len(input) != 6 {
		t.Fatalf("got %d input items, want the question, three replayed items and two outputs: %v", len(input), input)
	}
	if reasoning := input[1].(map[string]any); reasoning["type"] != "reasoning" || reasoning["encrypted_content"] != "enc-1" {
		t.Fatalf("item before the function calls = %v, want the reasoning item replayed", reasoning)
	}
	want := []any{
		map[string]any{"type": "function_call_output", "call_id": "call_1", "output": "晴，25 度"},
		map[string]any{"type": "function_call_output", "call_id": "call_2", "output": "错误：工具 clock 出错了。"},
	}
	if !reflect.DeepEqual(input[4:], want) {
		t.Fatalf("function call outputs = %v", input[4:])
	}
}

func TestALoadedToolIsDeclaredOnceRightAfterTheResultsThatLoadedItAndNotUpFront(t *testing.T) {
	client, base, got := fakeServer(t, http.StatusOK, "data: "+completed+"\n\n")
	call := func(id string) agent.ModelMessage {
		return agent.ModelMessage{Reply: &agent.Reply{Protocol: agent.OpenAI, Raw: []byte(`[{"type":"function_call","call_id":"` + id + `","name":"load_tools","arguments":"{}"}]`)}}
	}
	loads := func(id string) agent.ModelMessage {
		return agent.ModelMessage{Results: []agent.ToolResult{{UseID: id, Name: "load_tools", Text: "加载好了", Loads: []string{"dice_roll", "dice_removed"}}}}
	}

	_, err := client.Complete(context.Background(), port.LLMRequest{
		Endpoint: port.Endpoint{BaseURL: base, APIKey: "key"},
		Model:    "m",
		Tools:    []agent.ToolDecl{{Name: "clock", Description: "查时间"}, {Name: "dice_roll", Description: "掷骰子", Deferred: true}},
		Messages: []agent.ModelMessage{{User: []agent.Part{{Text: "掷个骰子"}}}, call("c1"), loads("c1"), call("c2"), loads("c2")},
	})

	if err != nil {
		t.Fatal(err)
	}
	names := func(tools any) []string {
		var out []string
		for _, tool := range tools.([]any) {
			out = append(out, tool.(map[string]any)["name"].(string))
		}
		return out
	}
	if up := names(got.body["tools"]); !slices.Equal(up, []string{"clock"}) {
		t.Fatalf("tools = %q, want only clock up front", up)
	}
	var types []string
	for _, item := range got.body["input"].([]any) {
		item := item.(map[string]any)
		typ, _ := item["type"].(string)
		types = append(types, typ)
		if typ == "additional_tools" {
			if loaded := names(item["tools"]); item["role"] != "developer" || !slices.Equal(loaded, []string{"dice_roll"}) {
				t.Fatalf("additional tools = %v, want dice_roll from the developer", item)
			}
		}
	}
	if want := []string{"", "function_call", "function_call_output", "additional_tools", "function_call", "function_call_output"}; !slices.Equal(types, want) {
		t.Fatalf("input items = %q, want %q", types, want)
	}
}

func TestReplyWithFunctionCallsKeepsItsReasoningWhenThinkingIsStripped(t *testing.T) {
	client, base, got := fakeServer(t, http.StatusOK, "data: "+completed+"\n\n")
	call := []byte(`[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"enc-1"},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"clock","arguments":"{}","status":"completed"}]`)
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key"},
		Model:     "gpt-test",
		MaxTokens: 100,
		Tools:     []agent.ToolDecl{{Name: "clock", Description: "查时间"}},
		Messages: []agent.ModelMessage{
			{User: []agent.Part{{Text: "几点了"}}},
			{Reply: &agent.Reply{Protocol: agent.OpenAI, Raw: call}, StripThinking: true},
			{Results: []agent.ToolResult{{UseID: "call_1", Name: "clock", Text: "12:00"}}},
		},
	}

	if _, err := client.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	input := got.body["input"].([]any)
	if len(input) != 4 || input[1].(map[string]any)["type"] != "reasoning" || input[1].(map[string]any)["encrypted_content"] != "enc-1" {
		t.Fatalf("input = %v, want the reasoning item replayed before the function call", input)
	}
}

func TestAnImageGoesBetweenItsTextPartsAsADataURL(t *testing.T) {
	client, base, got := fakeServer(t, http.StatusOK, "data: "+completed+"\n\n")
	data := []byte("\x89PNG\r\n\x1a\nimage")
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: base + "/v1", APIKey: "key-from-database"},
		Model:     "gpt-test",
		MaxTokens: 100,
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "看图"}, {Image: &agent.Image{Key: "images/k", ContentType: "image/png"}}, {Text: "完"}}}},
		Images:    map[string][]byte{"images/k": data},
	}

	if _, err := client.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	message := got.body["input"].([]any)[0].(map[string]any)
	want := []any{
		map[string]any{"type": "input_text", "text": "看图"},
		map[string]any{"type": "input_image", "image_url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)},
		map[string]any{"type": "input_text", "text": "完"},
	}
	if message["role"] != "user" || !reflect.DeepEqual(message["content"], want) {
		t.Fatalf("message = %v, want the user content %v", message, want)
	}
}
