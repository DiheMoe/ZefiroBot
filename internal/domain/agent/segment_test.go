package agent

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func userEntry(seq int64, text string) Entry {
	return Entry{Seq: seq, User: []Message{{
		SpeakerID: "abcdefgh123",
		Nickname:  "小明",
		Text:      text,
		At:        time.Date(2026, 12, 7, 7, 4, 0, 0, time.UTC),
		Addressed: true,
	}}}
}

func replyEntry(seq int64, p Protocol, text string) Entry {
	return Entry{Seq: seq, Reply: &Reply{Protocol: p, Raw: []byte(`[]`), Text: text}}
}

func refusedEntry(seq int64) Entry {
	return Entry{Seq: seq, Reply: &Reply{Protocol: Anthropic, Text: "refused", StopReason: StopRefusal}}
}

func TestModelMessagesStripThinkingOnlyFromKeptRepliesAndUseTextAcrossProtocols(t *testing.T) {
	entries := []Entry{
		userEntry(1, "folded question"),
		replyEntry(2, Anthropic, "folded answer"),
		userEntry(3, "kept question"),
		replyEntry(4, Anthropic, "kept answer"),
		{Seq: 5, Start: &Start{PersonaID: 2, Summary: "earlier", FirstKept: 3}},
		userEntry(6, "new question"),
		replyEntry(7, OpenAI, "answer from the other protocol"),
		userEntry(8, "failed turn"),
		userEntry(9, "latest"),
	}

	start, msgs := ModelMessages(entries, Anthropic, "", ImagesUnsupported)

	if start.PersonaID != 2 || start.Summary != "earlier" {
		t.Fatalf("start = %+v", start)
	}
	if len(msgs) != 5 {
		t.Fatalf("got %d messages, want 5: %+v", len(msgs), msgs)
	}
	first := msgs[0].User
	if len(first) != 2 || first[0].Text != SummaryText("earlier") || !strings.Contains(first[1].Text, "kept question") {
		t.Fatalf("summary and kept question should share the first user message: %+v", first)
	}
	if r := msgs[1]; r.Reply == nil || r.Reply.Text != "kept answer" || !r.StripThinking || r.TextOnly {
		t.Fatalf("kept reply = %+v", r)
	}
	if !strings.Contains(msgs[2].User[0].Text, "new question") {
		t.Fatalf("message 2 = %+v", msgs[2])
	}
	if r := msgs[3]; r.Reply == nil || r.StripThinking || !r.TextOnly {
		t.Fatalf("reply from the other protocol = %+v", r)
	}
	if last := msgs[4].User; len(last) != 2 || !strings.Contains(last[0].Text, "failed turn") || !strings.Contains(last[1].Text, "latest") {
		t.Fatalf("adjacent user entries should merge: %+v", last)
	}
	for _, msg := range msgs {
		for _, part := range msg.User {
			if strings.Contains(part.Text, "folded") {
				t.Fatal("folded entries must not be sent")
			}
		}
	}
}

func TestModelMessagesSkipATurnWithoutAnAnswerWithAllItsQuestions(t *testing.T) {
	for _, unanswered := range [][]Entry{
		{userEntry(4, "bad question"), refusedEntry(5)},
		{userEntry(4, "bad question"), userEntry(5, "another bad question"), refusedEntry(6)},
		{userEntry(4, "hard question"), {Seq: 5, Reply: &Reply{Protocol: Anthropic, Text: " \n", StopReason: StopMaxTokens}}},
		{userEntry(4, "question"), {Seq: 5, Reply: &Reply{Protocol: Anthropic, StopReason: StopEnd}}},
	} {
		entries := []Entry{{Seq: 1, Start: &Start{}}, userEntry(2, "first"), replyEntry(3, Anthropic, "answer")}
		entries = append(entries, unanswered...)
		entries = append(entries, userEntry(7, "next"))

		_, msgs := ModelMessages(entries, Anthropic, "", ImagesUnsupported)

		if len(msgs) != 3 || len(msgs[0].User) != 1 || !strings.Contains(msgs[0].User[0].Text, "first") ||
			msgs[1].Reply == nil || msgs[1].Reply.Text != "answer" ||
			len(msgs[2].User) != 1 || !strings.Contains(msgs[2].User[0].Text, "next") {
			t.Fatalf("messages = %+v", msgs)
		}
	}
}

func TestModelMessagesSkipAKeptQuestionRefusedAfterCompaction(t *testing.T) {
	entries := []Entry{
		userEntry(3, "kept question"),
		{Seq: 4, Start: &Start{Summary: "s", FirstKept: 3}},
		refusedEntry(5),
		userEntry(6, "next"),
	}

	_, msgs := ModelMessages(entries, Anthropic, "", ImagesUnsupported)

	if len(msgs) != 1 || len(msgs[0].User) != 2 || msgs[0].User[0].Text != SummaryText("s") || !strings.Contains(msgs[0].User[1].Text, "next") {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestCutKeepsWholeRecentTurnsWithinTheLimit(t *testing.T) {
	long := strings.Repeat("字", 500)
	entries := []Entry{
		{Seq: 1, Start: &Start{}},
		userEntry(2, "old"),
		replyEntry(3, Anthropic, long),
		userEntry(4, "recent"),
		replyEntry(5, Anthropic, "short"),
	}

	fold, firstKept, _ := Cut(entries, 100)
	if firstKept != 4 || len(fold) != 2 || fold[0].Seq != 2 || fold[1].Seq != 3 {
		t.Fatalf("Cut = %+v, %d", fold, firstKept)
	}

	fold, firstKept, over := Cut(entries, 10)
	if firstKept != 4 || len(fold) != 2 || !over {
		t.Fatalf("the newest answered turn must be kept and reported as over the limit: %+v, %d, %v", fold, firstKept, over)
	}

	fold, firstKept, _ = Cut(append(slices.Clone(entries), userEntry(6, long)), 100)
	if firstKept != 6 || len(fold) != 4 {
		t.Fatalf("an unanswered question over the limit must be kept and everything before it folded: %+v, %d", fold, firstKept)
	}
}

func TestATaskUpdateIsRepeatedAfterARefusedTurnAndKeptInTheSummaryInput(t *testing.T) {
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	user := func(seq int64) Entry {
		return Entry{Seq: seq, At: at.Add(time.Duration(seq) * time.Hour), User: []Message{{Text: "在吗"}}, TaskUpdates: []string{"任务 1 已经结束"}}
	}
	entries := []Entry{
		{Seq: 1, At: at, Start: &Start{}},
		user(2),
		{Seq: 3, Reply: &Reply{Text: "在", StopReason: StopEnd}},
		user(4),
		{Seq: 5, Reply: &Reply{StopReason: StopRefusal}},
	}
	if got := LastTurnAt(entries); !got.Equal(entries[1].At) {
		t.Errorf("LastTurnAt = %v, want the last answered turn at %v", got, entries[1].At)
	}
	if got := Transcript(entries[1:3]); !strings.Contains(got, "任务 1 已经结束") {
		t.Errorf("summary input = %q, want the task update in it", got)
	}
}

func TestCutNeverFoldsARefusedTurnIntoTheSummary(t *testing.T) {
	entries := []Entry{
		{Seq: 1, Start: &Start{}},
		userEntry(2, "old"),
		replyEntry(3, Anthropic, "old answer"),
		userEntry(4, "bad question"),
		refusedEntry(5),
		userEntry(6, "question"),
		replyEntry(7, Anthropic, strings.Repeat("字", 500)),
		userEntry(8, "recent"),
		replyEntry(9, Anthropic, "short"),
	}

	fold, firstKept, _ := Cut(entries, 100)

	var seqs []int64
	for _, e := range fold {
		seqs = append(seqs, e.Seq)
	}
	if firstKept != 8 || !slices.Equal(seqs, []int64{2, 3, 6, 7}) {
		t.Fatalf("Cut = %v, %d", seqs, firstKept)
	}
}

func callEntry(seq int64, p Protocol, fingerprint string) Entry {
	uses := []ToolUse{{ID: "call-1", Name: "web_search", Args: []byte(`{"query":"q"}`)}}
	return Entry{Seq: seq, Reply: &Reply{Protocol: p, Raw: []byte(`[]`), StopReason: StopToolUse, Uses: uses, Fingerprint: fingerprint}}
}

func resultsEntry(seq int64, text string) Entry {
	return Entry{Seq: seq, Results: []ToolResult{{UseID: "call-1", Name: "web_search", Text: text}}}
}

func TestModelMessagesSendToolCallsWithTheirResultsButNotThoseOfAnotherProtocolOrOfARefusedTurn(t *testing.T) {
	entries := []Entry{
		{Seq: 1, Start: &Start{}},
		userEntry(2, "asked under the other protocol"),
		callEntry(3, OpenAI, ""),
		resultsEntry(4, "result for the other protocol"),
		replyEntry(5, OpenAI, "answer from the other protocol"),
		userEntry(6, "refused question"),
		callEntry(7, Anthropic, ""),
		resultsEntry(8, "result before the refusal"),
		refusedEntry(9),
		userEntry(10, "question"),
		callEntry(11, Anthropic, ""),
		resultsEntry(12, "result"),
	}

	_, msgs := ModelMessages(entries, Anthropic, "", ImagesUnsupported)

	if len(msgs) != 5 {
		t.Fatalf("got %d messages, want 5: %+v", len(msgs), msgs)
	}
	if r := msgs[1]; r.Reply == nil || !r.TextOnly || r.Reply.Text != "answer from the other protocol" {
		t.Fatalf("message 1 = %+v, want the final answer of the other protocol as text", r)
	}
	if u := msgs[2].User; len(u) != 1 || !strings.Contains(u[0].Text, "question") || strings.Contains(u[0].Text, "refused") {
		t.Fatalf("message 2 = %+v, want only the question after the refused turn", msgs[2])
	}
	if r := msgs[3]; r.Reply == nil || len(r.Reply.Uses) != 1 || r.TextOnly || r.StripThinking {
		t.Fatalf("message 3 = %+v, want the tool call replayed as it is", r)
	}
	if r := msgs[4].Results; len(r) != 1 || r[0].Text != "result" || r[0].UseID != "call-1" {
		t.Fatalf("message 4 = %+v, want the results of the call", msgs[4])
	}
}

func TestModelMessagesStripThinkingFromEveryReplyUpToTheLastOneMadeUnderOtherToolsOrAnotherPlatformPrompt(t *testing.T) {
	entries := []Entry{
		{Seq: 1, Start: &Start{}},
		userEntry(2, "first"),
		{Seq: 3, Reply: &Reply{Protocol: Anthropic, Text: "made under the current tools", Fingerprint: "now"}},
		userEntry(4, "second"),
		callEntry(5, Anthropic, "before"),
		resultsEntry(6, "result"),
		{Seq: 7, Reply: &Reply{Protocol: Anthropic, Text: "made under other tools", Fingerprint: "before"}},
		userEntry(8, "third"),
		{Seq: 9, Reply: &Reply{Protocol: Anthropic, Text: "made after the change", Fingerprint: "now"}},
	}

	_, msgs := ModelMessages(entries, Anthropic, "now", ImagesUnsupported)

	var stripped []bool
	for _, msg := range msgs {
		if msg.Reply != nil {
			stripped = append(stripped, msg.StripThinking)
		}
	}
	if !slices.Equal(stripped, []bool{true, true, true, false}) {
		t.Fatalf("StripThinking of the replies = %v, want every reply up to the last stale one stripped", stripped)
	}
}

func TestCutNeverSplitsAToolCallFromItsResultsAndKeepsATurnWhoseToolsAreStillRunning(t *testing.T) {
	long := strings.Repeat("字", 500)
	entries := []Entry{
		{Seq: 1, Start: &Start{}},
		userEntry(2, "old"),
		callEntry(3, Anthropic, ""),
		resultsEntry(4, long),
		replyEntry(5, Anthropic, "old answer"),
		userEntry(6, "recent"),
		callEntry(7, Anthropic, ""),
		resultsEntry(8, "short"),
		replyEntry(9, Anthropic, "short"),
	}
	seqs := func(fold []Entry) []int64 {
		var out []int64
		for _, e := range fold {
			out = append(out, e.Seq)
		}
		return out
	}

	fold, firstKept, _ := Cut(entries, 100)
	if firstKept != 6 || !slices.Equal(seqs(fold), []int64{2, 3, 4, 5}) {
		t.Fatalf("Cut = %v, %d, want the old turn folded whole and the cut before the user entry 6", seqs(fold), firstKept)
	}

	running := append(slices.Clone(entries[:6]), callEntry(7, Anthropic, ""), resultsEntry(8, long))
	fold, firstKept, _ = Cut(running, 100)
	if firstKept != 6 || !slices.Equal(seqs(fold), []int64{2, 3, 4, 5}) {
		t.Fatalf("Cut = %v, %d, want the turn without a final answer kept although it is over the limit", seqs(fold), firstKept)
	}
}

func TestASkillReadInTheTurnStillBeingAnsweredSurvivesACompactionButOneReadEarlierDoesNot(t *testing.T) {
	read := func(seq int64, body string) Entry {
		return Entry{Seq: seq, Results: []ToolResult{{Name: ReadSkillTool, Text: body}}}
	}
	_, msgs := ModelMessages([]Entry{
		userEntry(1, "填表"),
		callEntry(2, Anthropic, ""),
		read(3, "以前读的"),
		replyEntry(4, Anthropic, "好了"),
		userEntry(5, "再填一张"),
		callEntry(6, Anthropic, ""),
		read(7, "刚读到的"),
		{Seq: 8, Start: &Start{FirstKept: 1}},
	}, Anthropic, "", ImagesUnknown)

	var bodies []string
	for _, m := range msgs {
		for _, r := range m.Results {
			bodies = append(bodies, r.Text)
		}
	}
	if want := []string{clearedText(ToolResult{Name: ReadSkillTool}), "刚读到的"}; !slices.Equal(bodies, want) {
		t.Fatalf("skill bodies = %q, want %q", bodies, want)
	}
}

func TestCutFoldsAnEarlierTurnThatNeverGotAFinalAnswer(t *testing.T) {
	long := strings.Repeat("字", 500)
	entries := []Entry{
		{Seq: 1, Start: &Start{}},
		userEntry(2, "stuck"),
		callEntry(3, Anthropic, ""),
		resultsEntry(4, long),
		userEntry(5, "next"),
	}

	fold, firstKept, _ := Cut(entries, 10)

	if firstKept != 5 || len(fold) != 3 || fold[0].Seq != 2 || fold[2].Seq != 4 {
		t.Fatalf("Cut = %+v, %d, want the stuck turn folded and only the last turn kept", fold, firstKept)
	}
}

func TestTheLatestImageOfAUserIsTheirOwnRatherThanTheOneTheyQuotedOrOneSomeoneElsePosted(t *testing.T) {
	latest := func(own Image) string {
		key, _ := LatestUserImage([]Entry{{Seq: 1, User: []Message{
			{SpeakerID: "a", Addressed: true, Images: []Image{own}, Quote: &Quote{Images: []Image{{Key: "images/quoted"}}}},
			{SpeakerID: "b", Images: []Image{{Skipped: SkippedDisabled}}},
		}}}, []plugin.Actor{{ID: "a"}})
		return key
	}

	if key := latest(Image{Key: "images/own"}); key != "images/own" {
		t.Fatalf("latest image = %q, want the user's own", key)
	}
	if key := latest(Image{Skipped: SkippedUnreadable}); key != "" {
		t.Fatalf("latest image = %q when the user's own could not be stored, want none", key)
	}
}
