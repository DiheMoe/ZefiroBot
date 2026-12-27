package agent

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

func TestAnIdleConversationIsFoldedOnceItsCacheExpiresUnlessSomeoneSpeaksWhileTheSummaryIsWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.settings.KeepTokens = 1000
		m.settings.Compaction = m.settings.Main
		var s *Service
		interrupted := false
		llm := &fakeLLM{respond: func(_ int, req port.LLMRequest) (port.LLMResponse, error) {
			if !isSummary(req) {
				return answer(strings.Repeat("答", 900), 100), nil
			}
			if !interrupted {
				interrupted = true
				submit(t, s, "第三个问题", "m3")
				time.Sleep(10 * time.Second)
				return port.LLMResponse{Text: "过时的摘要", StopReason: rules.StopEnd}, nil
			}
			return port.LLMResponse{Text: "新的摘要", StopReason: rules.StopEnd}, nil
		}}
		deps := testDeps(m, llm, &switches{})
		var d deliveries
		deps.Replies, m.alert = fakeReplies{deliver: d.deliver, working: noTyping}, d.alert
		s = New(deps)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go s.Run(ctx)
		requests := func() []port.LLMRequest {
			llm.mu.Lock()
			defer llm.mu.Unlock()
			return slices.Clone(llm.requests)
		}
		sent := func(req port.LLMRequest) string {
			var b strings.Builder
			for _, msg := range req.Messages {
				for _, p := range msg.User {
					b.WriteString(p.Text)
				}
			}
			return b.String()
		}

		submit(t, s, "第一个问题", "m1")
		time.Sleep(time.Minute)
		submit(t, s, "第二个问题", "m2")
		time.Sleep(fakeCacheTTL + time.Minute)
		synctest.Wait()

		got := requests()
		if len(got) != 4 || !isSummary(got[2]) {
			t.Fatalf("got %d requests, want two answers, a summary once the cache expired and the answer to the question asked meanwhile", len(got))
		}
		if third := sent(got[3]); !strings.Contains(third, "第一个问题") || !strings.Contains(third, "第三个问题") {
			t.Fatalf("the question asked while the summary was being written got %q, want the whole conversation", third)
		}

		time.Sleep(time.Hour)
		synctest.Wait()
		submit(t, s, "第四个问题", "m4")
		time.Sleep(time.Minute)
		synctest.Wait()

		got = requests()
		if len(got) != 6 || !isSummary(got[4]) {
			t.Fatalf("got %d requests, want one more summary and the fourth answer", len(got))
		}
		fourth := sent(got[5])
		if !strings.Contains(fourth, "新的摘要") || strings.Contains(fourth, "过时的摘要") || strings.Contains(fourth, "第一个问题") || !strings.Contains(fourth, "第三个问题") {
			t.Fatalf("after idling the request carried %q, want the new summary and only the latest turn", fourth)
		}
	})
}
