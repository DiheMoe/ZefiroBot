//go:build live

package openai

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestARealProviderAcceptsAThinkingToolCallReplayedWithItsResult(t *testing.T) {
	base, key, model := os.Getenv("OPENAI_LIVE_BASE_URL"), os.Getenv("OPENAI_LIVE_API_KEY"), os.Getenv("OPENAI_LIVE_MODEL")
	if base == "" || key == "" || model == "" {
		t.Skip("OPENAI_LIVE_BASE_URL, OPENAI_LIVE_API_KEY and OPENAI_LIVE_MODEL are not all set")
	}
	c := New("ZefiroBot/live-test")
	req := port.LLMRequest{
		Endpoint:  port.Endpoint{BaseURL: base, APIKey: key},
		Model:     model,
		Effort:    agent.EffortHigh,
		System:    []string{"要记下数字时调用 record 工具。"},
		Messages:  []agent.ModelMessage{{User: []agent.Part{{Text: "有一个正整数，它的 3 倍加 7 等于 2026 减去它的 5 倍再减 3。先推算出这个数，再调用 record 工具记下它，记好以后告诉我。"}}}},
		Tools:     []agent.ToolDecl{{Name: "record", Description: "记下一个数", Params: []plugin.Param{{Name: "value", Description: "要记下的数", Type: plugin.ParamInteger, Required: true}}}},
		MaxTokens: 16000,
		CacheKey:  "zefiro-live-test",
	}

	first, err := c.Complete(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Uses) == 0 {
		t.Fatalf("no tool call, stop %q, text %q", first.StopReason, first.Text)
	}
	if !hasThinking(t, first.Raw) {
		t.Fatalf("the reply has no encrypted reasoning to replay, pick a reasoning model that takes effort high: %s", first.Raw)
	}
	if first.Usage.Prompt() == 0 || first.Usage.Output == 0 {
		t.Fatalf("usage = %+v, want input and output tokens", first.Usage)
	}

	results := make([]agent.ToolResult, len(first.Uses))
	for i, u := range first.Uses {
		results[i] = agent.ToolResult{UseID: u.ID, Name: u.Name, Text: "已记下 " + string(u.Args)}
	}
	reply := &agent.Reply{Protocol: agent.OpenAI, Model: model, Raw: first.Raw, Text: first.Text, StopReason: first.StopReason, Uses: first.Uses}
	req.Messages = append(req.Messages, agent.ModelMessage{Reply: reply}, agent.ModelMessage{Results: results})
	second, err := c.Complete(t.Context(), req)
	if err != nil {
		t.Fatalf("replaying the thinking tool call: %v", err)
	}
	if !agent.Answered(second.StopReason, second.Text) {
		t.Fatalf("no answer after the tool result, stop %q, text %q", second.StopReason, second.Text)
	}
}

func hasThinking(t *testing.T, raw []byte) bool {
	t.Helper()
	var items []struct {
		Type             string `json:"type"`
		EncryptedContent string `json:"encrypted_content"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Type == "reasoning" && item.EncryptedContent != "" {
			return true
		}
	}
	return false
}
