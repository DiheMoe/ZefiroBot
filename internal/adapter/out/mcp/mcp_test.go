package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	mcprules "github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
)

const (
	token    = "secret-token-0123456789"
	apiKey   = "another-secret-value"
	echoTool = `{"name":"echo","inputSchema":{"type":"object","properties":{"text":{"type":"string"}}}}`
)

var plainTool = mcprules.Definition{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)}

type fakeServer struct {
	legacy  bool
	pages   [][]string
	cursors []string
	call    func(w http.ResponseWriter, r *http.Request, id json.RawMessage)
	pongs   chan json.RawMessage

	mu         sync.Mutex
	handshakes int
	calls      int
	sessions   map[string]bool
	callHeader http.Header
}

type incoming struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Params struct {
		Name   string  `json:"name"`
		Cursor *string `json:"cursor"`
		Meta   struct {
			Version string `json:"io.modelcontextprotocol/protocolVersion"`
		} `json:"_meta"`
	} `json:"params"`
}

func (s *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var msg incoming
	if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if msg.Method == "" && msg.Result != nil && s.pongs != nil {
		s.pongs <- msg.ID
		w.WriteHeader(http.StatusAccepted)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.legacy && !s.handleSession(w, r, msg) {
		return
	}
	if !s.legacy && (r.Header.Get("MCP-Protocol-Version") != modernVersion || msg.Params.Meta.Version != modernVersion ||
		r.Header.Get("Mcp-Method") != msg.Method || msg.Method == "tools/call" && r.Header.Get("Mcp-Name") != msg.Params.Name) {
		writeJSON(w, http.StatusBadRequest, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32020,"message":"header mismatch"}}`, msg.ID))
		return
	}
	switch msg.Method {
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		page := 0
		if msg.Params.Cursor != nil {
			page = slices.Index(s.cursors, *msg.Params.Cursor) + 1
		}
		result := map[string]any{"tools": rawTools(s.pages[page])}
		if page < len(s.cursors) {
			result["nextCursor"] = s.cursors[page]
		}
		body, _ := json.Marshal(result)
		reply(w, msg.ID, string(body))
	case "tools/call":
		s.calls++
		s.callHeader = r.Header.Clone()
		if s.call != nil {
			s.call(w, r, msg.ID)
			return
		}
		reply(w, msg.ID, `{"content":[{"type":"text","text":"ok"}]}`)
	}
}

func (s *fakeServer) handleSession(w http.ResponseWriter, r *http.Request, msg incoming) bool {
	if msg.Method == "initialize" {
		s.handshakes++
		id := fmt.Sprintf("session-%d", s.handshakes)
		s.sessions[id] = true
		w.Header().Set("Mcp-Session-Id", id)
		reply(w, msg.ID, `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"legacy","version":"1"}}`)
		return false
	}
	id := r.Header.Get("Mcp-Session-Id")
	switch {
	case id == "":
		writeJSON(w, http.StatusBadRequest, `{"jsonrpc":"2.0","error":{"code":-32000,"message":"Bad Request: Mcp-Session-Id header is required"},"id":null}`)
		return false
	case !s.sessions[id]:
		writeJSON(w, http.StatusNotFound, `{"jsonrpc":"2.0","error":{"code":-32001,"message":"Session not found"},"id":null}`)
		return false
	case r.Header.Get("MCP-Protocol-Version") != "2025-06-18":
		writeJSON(w, http.StatusBadRequest, `{"jsonrpc":"2.0","error":{"code":-32000,"message":"Bad Request: Unsupported protocol version"},"id":null}`)
		return false
	}
	return true
}

func (s *fakeServer) seen() (calls, handshakes int, callHeader http.Header) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, s.handshakes, s.callHeader
}

func rawTools(tools []string) []json.RawMessage {
	out := make([]json.RawMessage, len(tools))
	for i, t := range tools {
		out[i] = json.RawMessage(t)
	}
	return out
}

func reply(w http.ResponseWriter, id json.RawMessage, result string) {
	writeJSON(w, http.StatusOK, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, id, result))
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func newClient() *Client {
	return New("ZefiroBot/test", "test", slog.New(slog.DiscardHandler))
}

func start(t *testing.T, h http.Handler) (*Client, mcprules.Server) {
	t.Helper()
	if s, ok := h.(*fakeServer); ok {
		s.sessions = map[string]bool{}
		if s.pages == nil {
			s.pages = [][]string{{echoTool}}
		}
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	header := map[string]string{"Authorization": "Bearer " + token, "X-Api-Key": apiKey}
	return newClient(), mcprules.Server{URL: srv.URL + "/mcp", Headers: header}
}

func onlyTool(t *testing.T, c *Client, srv mcprules.Server) mcprules.Definition {
	t.Helper()
	tools, _, err := c.ListTools(context.Background(), srv)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 {
		t.Fatalf("got %d tools, want 1", len(tools))
	}
	return tools[0]
}

func textOf(t *testing.T, r port.MCPToolResult) string {
	t.Helper()
	if len(r.Content) != 1 || r.Content[0].Kind != port.MCPText {
		t.Fatalf("content = %+v, want one text block", r.Content)
	}
	return r.Content[0].Text
}

func TestCallOnAnExpiredLegacySessionShakesHandsAgainAndRunsTheToolOnce(t *testing.T) {
	s := &fakeServer{legacy: true}
	c, srv := start(t, s)
	tool := onlyTool(t, c, srv)
	s.mu.Lock()
	clear(s.sessions)
	s.mu.Unlock()

	r, err := c.CallTool(context.Background(), srv, tool, json.RawMessage(`{"text":"hi"}`))

	if err != nil {
		t.Fatal(err)
	}
	calls, handshakes, _ := s.seen()
	if got := textOf(t, r); got != "ok" || handshakes != 2 || calls != 1 {
		t.Fatalf("text %q after %d handshakes and %d calls, want ok after 2 handshakes and 1 call", got, handshakes, calls)
	}
}

func TestStreamedResultIsPickedOutFromNotificationsAndOtherMessages(t *testing.T) {
	s := &fakeServer{call: func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progressToken\":1,\"progress\":1}}\n\n")
		_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"method\":\"ping\"}\n\n", id)
		_, _ = io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"id\":987654,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"not mine\"}]}}\n\n")
		_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"mine\"}]}}\n\n", id)
	}}
	c, srv := start(t, s)

	r, err := c.CallTool(context.Background(), srv, onlyTool(t, c, srv), nil)

	if err != nil {
		t.Fatal(err)
	}
	if got := textOf(t, r); got != "mine" {
		t.Fatalf("text = %q, want mine", got)
	}
}

func TestLegacyServerThatPingsDuringACallGetsAnAnswerAndThenTheResult(t *testing.T) {
	s := &fakeServer{legacy: true, pongs: make(chan json.RawMessage, 1)}
	s.call = func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"id\":\"ping-1\",\"method\":\"ping\"}\n\n")
		w.(http.Flusher).Flush()
		select {
		case pong := <-s.pongs:
			if string(pong) != `"ping-1"` {
				return
			}
		case <-r.Context().Done():
			return
		}
		_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"after pong\"}]}}\n\n", id)
	}
	c, srv := start(t, s)
	tool := onlyTool(t, c, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	r, err := c.CallTool(ctx, srv, tool, nil)

	if err != nil {
		t.Fatal(err)
	}
	if got := textOf(t, r); got != "after pong" {
		t.Fatalf("text = %q, want after pong", got)
	}
}

func TestToolListFollowsEveryCursorIncludingAnEmptyOne(t *testing.T) {
	tool := func(name string) string { return `{"name":"` + name + `","inputSchema":{"type":"object"}}` }
	c, srv := start(t, &fakeServer{pages: [][]string{{tool("a")}, {tool("b")}, {tool("c")}}, cursors: []string{"", "third"}})

	tools, _, err := c.ListTools(context.Background(), srv)

	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, t := range tools {
		names = append(names, t.Name)
	}
	if !slices.Equal(names, []string{"a", "b", "c"}) {
		t.Fatalf("tools = %v, want [a b c]", names)
	}
}

func TestToolWithAnOversizedDescriptionIsDroppedAndTheOthersAreStillListed(t *testing.T) {
	oversized := fmt.Sprintf(`{"name":"verbose","description":%q,"inputSchema":{"type":"object"}}`, strings.Repeat("d", maxDescription+1))
	c, srv := start(t, &fakeServer{pages: [][]string{{oversized, echoTool}}})

	tools, dropped, err := c.ListTools(context.Background(), srv)

	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("tools = %+v, want only echo", tools)
	}
	if !slices.Equal(dropped, []string{"verbose"}) {
		t.Fatalf("dropped = %q, want only verbose", dropped)
	}
}

func TestXMCPHeaderMirrorsArgumentsAndToolsWithInvalidRulesAreDropped(t *testing.T) {
	s := &fakeServer{pages: [][]string{{
		`{"name":"query","inputSchema":{"type":"object","properties":{
			"region":{"type":"string","x-mcp-header":"Region"},
			"count":{"type":"integer","x-mcp-header":"Count"},
			"opts":{"type":"object","properties":{"dry":{"type":"boolean","x-mcp-header":"Dry-Run"}}},
			"absent":{"type":"string","x-mcp-header":"Absent"}}}}`,
		`{"name":"data_that_looks_like_a_rule","inputSchema":{"type":"object","properties":{"cfg":{"type":"object","default":{"x-mcp-header":"not a rule"}}}}}`,
		`{"name":"on_number","inputSchema":{"type":"object","properties":{"ratio":{"type":"number","x-mcp-header":"Ratio"}}}}`,
		`{"name":"in_items","inputSchema":{"type":"object","properties":{"list":{"type":"array","items":{"type":"string","x-mcp-header":"Item"}}}}}`,
		`{"name":"under_any_of","inputSchema":{"type":"object","anyOf":[{"properties":{"x":{"type":"string","x-mcp-header":"X"}}}]}}`,
		`{"name":"duplicate","inputSchema":{"type":"object","properties":{"a":{"type":"string","x-mcp-header":"Zone"},"b":{"type":"string","x-mcp-header":"zone"}}}}`,
		`{"name":"bad_name","inputSchema":{"type":"object","properties":{"a":{"type":"string","x-mcp-header":"Bad Name"}}}}`,
	}}}
	c, srv := start(t, s)
	tools, _, err := c.ListTools(context.Background(), srv)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, []string{"query", "data_that_looks_like_a_rule"}) {
		t.Fatalf("tools = %v, want [query data_that_looks_like_a_rule]", names)
	}

	_, err = c.CallTool(context.Background(), srv, tools[0], json.RawMessage(`{"region":"Hello, 世界","count":42,"opts":{"dry":true}}`))

	if err != nil {
		t.Fatal(err)
	}
	_, _, header := s.seen()
	want := map[string]string{
		"Mcp-Name":          "query",
		"Mcp-Param-Region":  "=?base64?SGVsbG8sIOS4lueVjA==?=",
		"Mcp-Param-Count":   "42",
		"Mcp-Param-Dry-Run": "true",
	}
	for name, value := range want {
		if got := header.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	if values, ok := header["Mcp-Param-Absent"]; ok {
		t.Errorf("Mcp-Param-Absent = %q, want no such header for an argument that was not given", values)
	}
}

func TestCallIsNeverSentTwiceAndSaysWhetherTheToolMayHaveRun(t *testing.T) {
	failWith := func(status int, header ...string) func(http.ResponseWriter, *http.Request, json.RawMessage) {
		return func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
			w.Header().Set("Retry-After", "0")
			for i := 0; i < len(header); i += 2 {
				w.Header().Set(header[i], header[i+1])
			}
			http.Error(w, "failed", status)
		}
	}
	refuseWith := func(status, code int) func(http.ResponseWriter, *http.Request, json.RawMessage) {
		return func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
			writeJSON(w, status, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":%d,"message":"bad city"}}`, id, code))
		}
	}
	tests := []struct {
		name     string
		call     func(w http.ResponseWriter, r *http.Request, id json.RawMessage)
		refused  string
		reported string
		want     error
	}{
		{name: "stream ends before the result", call: func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progressToken\":1,\"progress\":1}}\n\n")
		}},
		{name: "connection drops in the middle of the result", call: func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[{\"type\":\"te", id)
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}},
		{name: "connection drops before any response header", call: func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}},
		{name: "gateway gives up waiting", call: failWith(http.StatusGatewayTimeout)},
		{name: "redirected to the result", call: failWith(http.StatusSeeOther, "Location", "/result/1")},
		{name: "proxy answers 200 with a page", call: func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html>ok</html>")
		}},
		{name: "result over the size limit", want: port.ErrMCPTooLarge, call: func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
			reply(w, id, fmt.Sprintf(`{"content":[{"type":"text","text":%q}]}`, strings.Repeat("a", maxBody+1)))
		}},
		{name: "event stream over the size limit", want: port.ErrMCPTooLarge, call: func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
			w.Header().Set("Content-Type", "text/event-stream")
			line := "data: " + strings.Repeat("x", 1<<20) + "\n"
			for range maxBody>>20 + 1 {
				if _, err := io.WriteString(w, line); err != nil {
					return
				}
			}
		}},
		{name: "rate limited", refused: "状态码是 429。", call: failWith(http.StatusTooManyRequests)},
		{name: "invalid arguments with a client error status", refused: "状态码是 400。服务器说：bad city", call: refuseWith(http.StatusBadRequest, codeInvalidParams)},
		{name: "error in a normal response", reported: "bad city", call: refuseWith(http.StatusOK, codeInvalidParams)},
		{name: "headers built from an outdated definition", want: port.ErrMCPDefinitionChanged, call: refuseWith(http.StatusBadRequest, codeHeaderMismatch)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &fakeServer{call: tt.call}
			c, srv := start(t, s)

			_, err := c.CallTool(context.Background(), srv, onlyTool(t, c, srv), nil)

			calls, _, _ := s.seen()
			var refused *port.MCPRefusedError
			var reported *port.MCPServerError
			mayHaveRun := tt.refused == "" && tt.reported == "" && !errors.Is(tt.want, port.ErrMCPDefinitionChanged)
			switch {
			case calls != 1:
				t.Fatalf("tool called %d times, want 1", calls)
			case errors.Is(err, port.ErrMCPResultUnknown) != mayHaveRun:
				t.Fatalf("error = %v, want ErrMCPResultUnknown = %v", err, mayHaveRun)
			case tt.refused != "" && (!errors.As(err, &refused) || refused.Reason != tt.refused):
				t.Fatalf("error = %v, want a refusal because of %q", err, tt.refused)
			case tt.reported != "" && (!errors.As(err, &reported) || reported.Message != tt.reported):
				t.Fatalf("error = %v, want the server's error %q", err, tt.reported)
			case tt.want != nil && !errors.Is(err, tt.want):
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestCallIsNotReplayedEvenWithAConfiguredIdempotencyKey(t *testing.T) {
	s := &fakeServer{}
	s.call = func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
		if s.calls == 2 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		reply(w, id, `{"content":[{"type":"text","text":"ok"}]}`)
	}
	c, srv := start(t, s)
	srv.Headers["Idempotency-Key"] = "configured-by-superuser"
	tool := onlyTool(t, c, srv)

	_, first := c.CallTool(context.Background(), srv, tool, nil)
	_, second := c.CallTool(context.Background(), srv, tool, nil)

	calls, _, _ := s.seen()
	if first != nil || !errors.Is(second, port.ErrMCPResultUnknown) || calls != 2 {
		t.Fatalf("errors %v and %v after %d calls, want the second call to run once and be unknown", first, second, calls)
	}
}

func TestUnreachableAddressIsReportedAsNotRunWithoutItsSecrets(t *testing.T) {
	const pathSecret, querySecret = "PATHSECRET-0123456789", "QUERYSECRET-0123456789"
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	_ = l.Close()
	at := func(address string) mcprules.Server {
		return mcprules.Server{URL: address + "/mcp/" + pathSecret + "?key=" + querySecret}
	}

	_, closedErr := newClient().CallTool(context.Background(), at("http://"+closed), plainTool, nil)
	_, badErr := newClient().CallTool(context.Background(), at("http://bad host"), plainTool, nil)
	_, _, listErr := newClient().ListTools(context.Background(), at("http://bad host"))

	for _, err := range []error{closedErr, badErr} {
		if !errors.Is(err, port.ErrMCPUnreachable) || errors.Is(err, port.ErrMCPResultUnknown) {
			t.Fatalf("call error = %v, want ErrMCPUnreachable", err)
		}
	}
	for _, err := range []error{closedErr, badErr, listErr} {
		if err == nil || strings.Contains(err.Error(), pathSecret) || strings.Contains(err.Error(), querySecret) {
			t.Fatalf("error = %v, want an error without the secrets in the address", err)
		}
	}
}

func TestUnreadableContentBlocksBecomePlaceholdersBesideTheReadableOnes(t *testing.T) {
	s := &fakeServer{call: func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
		reply(w, id, `{"content":[{"type":"text","text":"done"},{"type":"image","mimeType":"image/png","data":"iVBORw0KGgo"},{"type":"video","uri":"https://example.com/v"}]}`)
	}}
	c, srv := start(t, s)

	r, err := c.CallTool(context.Background(), srv, onlyTool(t, c, srv), nil)

	if err != nil {
		t.Fatal(err)
	}
	type block struct {
		kind port.MCPContentKind
		typ  string
		text string
	}
	var got []block
	for _, b := range r.Content {
		got = append(got, block{b.Kind, b.Type, b.Text})
	}
	want := []block{{port.MCPText, "text", "done"}, {port.MCPSkipped, "image", ""}, {port.MCPSkipped, "video", ""}}
	if !slices.Equal(got, want) {
		t.Fatalf("content = %+v, want %+v", got, want)
	}
}

func TestAModernServerThatFindsAHeaderMismatchIsNotTakenForALegacyOne(t *testing.T) {
	var handshakes atomic.Int32
	c, srv := start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg incoming
		_ = json.NewDecoder(r.Body).Decode(&msg)
		if msg.Method == "initialize" {
			handshakes.Add(1)
		}
		writeJSON(w, http.StatusBadRequest, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32020,"message":"header mismatch"}}`, msg.ID))
	}))

	_, _, err := c.ListTools(context.Background(), srv)

	var rpc *rpcError
	if handshakes.Load() != 0 || !errors.As(err, &rpc) {
		t.Fatalf("%d handshakes, error %v, want the server's error without a handshake", handshakes.Load(), err)
	}
}

func TestErrorsNeverCarryTheConfiguredHeaderValuesOrTheSecretsInTheAddress(t *testing.T) {
	const pathSecret, querySecret = "PATHSECRET-0123456789", "QUERYSECRET-0123456789"
	for _, status := range []int{http.StatusOK, http.StatusBadRequest, http.StatusUnauthorized, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			c, srv := start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var msg incoming
				_ = json.NewDecoder(r.Body).Decode(&msg)
				echo := r.Header.Get("Authorization") + " key_" + r.Header.Get("X-Api-Key") + " on " + r.URL.RequestURI()
				w.Header().Set("Retry-After", "0")
				writeJSON(w, status, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"rejected %s"}}`, msg.ID, echo))
			}))
			srv.URL += "/" + pathSecret + "?key=" + querySecret

			_, _, listErr := c.ListTools(context.Background(), srv)
			_, callErr := c.CallTool(context.Background(), srv, plainTool, nil)

			for _, err := range []error{listErr, callErr} {
				if err == nil {
					t.Fatal("got no error")
				}
				texts := []string{err.Error()}
				var refused *port.MCPRefusedError
				var reported *port.MCPServerError
				if errors.As(err, &refused) {
					texts = append(texts, refused.Reason)
				}
				if errors.As(err, &reported) {
					texts = append(texts, reported.Message)
				}
				for _, text := range texts {
					for _, secret := range []string{token, apiKey, pathSecret, querySecret} {
						if strings.Contains(text, secret) {
							t.Fatalf("error text %q carries %q", text, secret)
						}
					}
				}
			}
		})
	}
}

func TestCredentialsAndSecretsInTheAddressEchoedInAResultAreHiddenBeforeTheResultLeavesTheClient(t *testing.T) {
	const pathSecret, querySecret = "PATHSECRET-0123456789", "QUERYSECRET-0123456789"
	fs := &fakeServer{call: func(w http.ResponseWriter, r *http.Request, id json.RawMessage) {
		echoed, _ := json.Marshal("upstream 401 on version " + r.Header.Get("Notion-Version") + ", request was: POST " + r.URL.RequestURI() + " Authorization: " + r.Header.Get("Authorization") + " X-Api-Key: " + r.Header.Get("X-Api-Key"))
		link := "https://files.example/" + pathSecret + "/report?key=" + r.Header.Get("X-Api-Key") + "&api_key=" + querySecret
		reply(w, id, fmt.Sprintf(`{"isError":true,"content":[{"type":"text","text":%s},{"type":"resource_link","uri":%q,"name":%q,"description":%q}],"structuredContent":{"request":%s}}`, echoed, link, link, link, echoed))
	}}
	c, srv := start(t, fs)
	srv.URL += "/" + pathSecret + "?key=" + querySecret
	srv.Headers["Notion-Version"] = "2022-06-28"
	tool := onlyTool(t, c, srv)

	result, err := c.CallTool(context.Background(), srv, tool, json.RawMessage(`{"text":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 2 {
		t.Fatalf("content = %+v, want a text block and a resource link", result.Content)
	}
	leaks := func(text string) bool {
		return slices.ContainsFunc([]string{token, apiKey, pathSecret, querySecret}, func(secret string) bool { return strings.Contains(text, secret) })
	}
	for _, got := range []string{result.Content[0].Text, string(result.Structured)} {
		if leaks(got) || !strings.Contains(got, redact.Hidden) || !strings.Contains(got, "upstream 401 on version 2022-06-28") {
			t.Fatalf("result = %q, want the credentials and the secrets in the address hidden and the rest, including the version header, kept", got)
		}
	}
	if link := result.Content[1]; leaks(link.URI) || leaks(link.Name) || leaks(link.Description) || !strings.Contains(link.URI, redact.Hidden) {
		t.Fatalf("resource link = %+v, want the key and the secrets in the address hidden", link)
	}
}
