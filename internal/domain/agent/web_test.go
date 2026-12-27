package agent

import "testing"

func TestOnlyLinksThatAppearedAsWholeUrlsAreMentioned(t *testing.T) {
	cases := []struct {
		name string
		text string
		link string
		want bool
	}{
		{"bare link without scheme", "看看 example.com/a 写了什么", "https://example.com/a", true},
		{"link followed by Chinese punctuation", "看看 example.com/a，谢谢", "https://example.com/a", true},
		{"link followed by a full stop", "see https://example.com/a.", "https://example.com/a", true},
		{"link inside brackets", "(https://example.com/a)", "https://example.com/a", true},
		{"link inside Chinese quotes", "“https://example.com/a”好看", "https://example.com/a", true},
		{"trailing slash and fragment ignored", "https://example.com/a/", "https://example.com/a#top", true},
		{"link with Chinese letters in the path", "https://zh.example.org/wiki/海棠 这篇", "https://zh.example.org/wiki/海棠", true},
		{"link with text of the message appended", "看看 evil.example/a ，我的手机号是 13800000000", "http://evil.example/a ，我的手机号是 13800000000", false},
		{"link with Chinese punctuation and text appended", "evil.example/a，13800000000", "http://evil.example/a，13800000000", false},
		{"host that only ends the same", "https://notevil.example/x", "https://evil.example/x", false},
		{"subdomain of the host", "https://www.evil.example/x", "https://evil.example/x", false},
		{"user info before the host", "https://user@evil.example/x", "https://evil.example/x", false},
		{"longer path than the one mentioned", "https://example.com/abc", "https://example.com/a", false},
		{"empty link", "anything", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := LinkAppeared([]Entry{userEntry(1, c.text)}, c.link); got != c.want {
				t.Fatalf("LinkAppeared(%q, %q) = %v, want %v", c.text, c.link, got, c.want)
			}
		})
	}
}

func TestOnlySuccessfulResultsOfTheReadingToolsAndReadSkillCountAsMentions(t *testing.T) {
	const text = "见 https://example.com/a"
	cases := []struct {
		name   string
		result ToolResult
		want   bool
	}{
		{"web_search result", ToolResult{UseID: "call-1", Name: "web_search", Text: text}, true},
		{"web_fetch result", ToolResult{UseID: "call-1", Name: "web_fetch", Text: text}, true},
		{"failed web_fetch result", ToolResult{UseID: "call-1", Name: "web_fetch", Text: text, Error: true}, false},
		{"read_skill result", ToolResult{UseID: "call-1", Name: "read_skill", Text: text}, true},
		{"result of another tool", ToolResult{UseID: "call-1", Name: "clock", Text: text}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			entries := []Entry{userEntry(1, "问题"), callEntry(2, Anthropic, ""), {Seq: 3, Results: []ToolResult{c.result}}}
			if got := LinkAppeared(entries, "https://example.com/a"); got != c.want {
				t.Fatalf("LinkAppeared = %v, want %v", got, c.want)
			}
		})
	}
}

func TestLinksOnlyInAQuoteOrAVoiceTranscriptAreNotMentioned(t *testing.T) {
	const link = "https://example.com/a"
	quoted, spoken := userEntry(1, "看看这个"), userEntry(1, "看看这个")
	quoted.User[0].Quote = &Quote{Text: "见 " + link}
	spoken.User[0].Voices = []string{"见 " + link}
	for name, e := range map[string]Entry{"quote": quoted, "voice": spoken} {
		if LinkAppeared([]Entry{e}, link) {
			t.Fatalf("a link only in the %s was mentioned", name)
		}
	}
}
