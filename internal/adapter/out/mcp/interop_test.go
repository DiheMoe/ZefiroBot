package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	mcprules "github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
)

const interopSession = "interop-session"

type echoInput struct {
	Text string `json:"text"`
}

type echoOutput struct {
	Echo   string `json:"echo"`
	Length int    `json:"length"`
}

func newSDKServer() *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "interop", Version: "1"}, &sdk.ServerOptions{
		GetSessionID: func() string { return interopSession },
	})
	sdk.AddTool(s, &sdk.Tool{Name: "echo", Description: "echo the text"}, func(_ context.Context, _ *sdk.CallToolRequest, in echoInput) (*sdk.CallToolResult, echoOutput, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "echo: " + in.Text}}}, echoOutput{Echo: in.Text, Length: len(in.Text)}, nil
	})
	return s
}

type observer struct {
	next http.Handler

	mu          sync.Mutex
	initializes int
	callHeader  http.Header
	callType    string
}

func (o *observer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(data))
	var msg struct {
		Method string `json:"method"`
	}
	_ = json.Unmarshal(data, &msg)
	o.next.ServeHTTP(w, r)
	o.mu.Lock()
	defer o.mu.Unlock()
	switch msg.Method {
	case "initialize":
		o.initializes++
	case methodCall:
		o.callHeader = r.Header.Clone()
		o.callType = w.Header().Get("Content-Type")
	}
}

func TestClientListsAndCallsToolsOnTheOfficialGoSDKServerInEveryStreamableHTTPMode(t *testing.T) {
	for _, stateless := range []bool{false, true} {
		for _, jsonResponse := range []bool{false, true} {
			t.Run(fmt.Sprintf("stateless=%v,json=%v", stateless, jsonResponse), func(t *testing.T) {
				handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return newSDKServer() }, &sdk.StreamableHTTPOptions{
					Stateless:    stateless,
					JSONResponse: jsonResponse,
				})
				o := &observer{next: handler}
				hs := httptest.NewServer(o)
				t.Cleanup(hs.Close)
				c, srv := newClient(), mcprules.Server{URL: hs.URL + "/mcp"}

				tool := onlyTool(t, c, srv)
				r, err := c.CallTool(context.Background(), srv, tool, json.RawMessage(`{"text":"hi"}`))

				if err != nil {
					t.Fatal(err)
				}
				if tool.Name != "echo" || tool.OutputSchema == nil {
					t.Fatalf("tool = %+v, want echo with an output schema", tool)
				}
				if got := textOf(t, r); got != "echo: hi" {
					t.Fatalf("text = %q, want %q", got, "echo: hi")
				}
				var structured echoOutput
				if err := json.Unmarshal(r.Structured, &structured); err != nil || structured != (echoOutput{Echo: "hi", Length: 2}) {
					t.Fatalf("structuredContent = %s, want {\"echo\":\"hi\",\"length\":2}", r.Structured)
				}

				// 客户端收到结果时服务器的 handler 可能还没返回，observer 在它返回以后才记录，Close 会等它返回。
				hs.Close()
				o.mu.Lock()
				defer o.mu.Unlock()
				wantType := map[bool]string{false: "text/event-stream", true: "application/json"}[jsonResponse]
				if o.callType != wantType {
					t.Fatalf("tools/call answered as %q, want %q", o.callType, wantType)
				}
				got := []any{o.initializes, o.callHeader.Get("Mcp-Session-Id"), o.callHeader.Get("MCP-Protocol-Version")}
				want := []any{1, interopSession, legacyVersions[0]}
				if stateless {
					want = []any{0, "", modernVersion}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("initializes, session and version on tools/call = %v, want %v", got, want)
				}
			})
		}
	}
}
