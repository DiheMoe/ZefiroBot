package qq

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestTypingStopsAtItsLimitAndTheAnswerTakesOnlyTheRemainingRepliesUnderItsOwnMsgSeqs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := zerinotest.New(t, nil)
		a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot()}}
		private := plugin.Workspace{Kind: plugin.Private, ID: "u"}

		stop := a.ShowTyping(t.Context(), private, "m1")
		time.Sleep(5 * typingEvery)
		stop()
		if err := a.Deliver(t.Context(), private, "m1", port.AgentReply{Text: strings.Repeat("这是一句话。", 800)}, nil); err != nil {
			t.Fatal(err)
		}

		sent := h.Sent()
		if got := msgTypes(sent); !slices.Equal(got, []int{6, 6, 6, 2}) {
			t.Fatalf("message types = %v, want %d typing notices and then the answer cut to the one reply they left", got, typingLimit)
		}
		seqs := sentSeqs(h)
		for i, seq := range seqs {
			if slices.Contains(seqs[:i], seq) {
				t.Fatalf("msg_seq %v, want every message on m1 to have its own msg_seq", seqs)
			}
		}
	})
}
