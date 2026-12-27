package qa

import (
	"context"
	"slices"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestGluedPairCommandsLeaveChatAlone(t *testing.T) {
	commands := New(nil).Commands
	i := slices.IndexFunc(commands, func(c plugin.Command) bool { return slices.Contains(c.Names, "我问") })
	recognize := commands[i].Kind.Recognizer()
	tests := []struct {
		args string
		want bool
	}{
		{"他你答应了没", false},
		{"今天吃什么你答火锅", true},
		{"他你答应了吗你答应了", false},
		{"他你答应了吗你答好", true},
	}
	for _, tt := range tests {
		got, err := recognize(t.Context(), plugin.Call{Args: tt.args})
		if err != nil || got != tt.want {
			t.Errorf("我问%s = %t, %v, want %t", tt.args, got, err, tt.want)
		}
	}
}

type onePair struct {
	Pairs
	answer string
}

func (p onePair) Find(_ context.Context, _ plugin.Workspace, _, question string) (Pair, bool, error) {
	return Pair{Question: question, Answer: p.answer}, true, nil
}

func TestAnAnswerMentionsTheMembersInItInAGroupAndIsSentAsWrittenInPrivate(t *testing.T) {
	tests := []struct {
		kind         plugin.WorkspaceKind
		answer       string
		wantText     string
		wantMentions []string
	}{
		{plugin.Group, "<@A> 别叫<@B>了", "别叫了", []string{"A", "B"}},
		{plugin.Group, "<@A>", "", []string{"A"}},
		{plugin.Private, "<@A> 别叫了", "<@A> 别叫了", nil},
	}
	for _, tt := range tests {
		match := New(onePair{answer: tt.answer}).Match
		call := plugin.Call{Workspace: plugin.Workspace{Kind: tt.kind, ID: "w"}, Actor: plugin.Actor{ID: "u"}, Args: "叫谁"}
		got, ok, err := match(t.Context(), call)
		if err != nil || !ok || got.Text != tt.wantText || !slices.Equal(got.Mentions, tt.wantMentions) {
			t.Errorf("answering %q in a %v workspace = %q mentioning %q, %t, %v, want %q mentioning %q", tt.answer, tt.kind, got.Text, got.Mentions, ok, err, tt.wantText, tt.wantMentions)
		}
	}
}

type usedPairs struct {
	Pairs
	used   Usage
	stored bool
}

func (p *usedPairs) Set(_ context.Context, _ plugin.Workspace, _ string, _ Pair, admit func(Usage) error) error {
	err := admit(p.used)
	p.stored = err == nil
	return err
}

func TestAPairThatWouldGoOverItsQuotaIsNotStored(t *testing.T) {
	const mb = 1 << 20
	tests := []struct {
		command string
		used    Usage
		image   int
		want    bool
	}{
		{"我问", Usage{Pairs: 29}, 0, true},
		{"我问", Usage{Pairs: 30}, 0, false},
		{"我问", Usage{ImageBytes: 20*mb - 5}, 5, true},
		{"我问", Usage{ImageBytes: 20*mb - 5}, 6, false},
		{"我问", Usage{ImageBytes: 20*mb + 5}, 0, true},
		{"有人问", Usage{Pairs: 99}, 0, true},
		{"有人问", Usage{Pairs: 100}, 0, false},
		{"有人问", Usage{ImageBytes: 50*mb - 5}, 5, true},
		{"有人问", Usage{ImageBytes: 50*mb - 5}, 6, false},
	}
	for _, tt := range tests {
		pairs := &usedPairs{used: tt.used}
		commands := New(pairs).Commands
		i := slices.IndexFunc(commands, func(c plugin.Command) bool { return slices.Contains(c.Names, tt.command) })
		call := plugin.Call{Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"}, Actor: plugin.Actor{ID: "u"}, Args: "吃什么你答火锅"}
		if tt.image > 0 {
			call.Images = []plugin.ImageAttachment{{Fetch: func(context.Context, int) (plugin.Image, error) {
				return plugin.Image{ContentType: "image/png", Data: make([]byte, tt.image)}, nil
			}}}
		}
		if _, err := commands[i].Run(t.Context(), call); err != nil {
			t.Fatal(err)
		}
		if pairs.stored != tt.want {
			t.Errorf("%s with %d image bytes on top of %+v stored = %t, want %t", tt.command, tt.image, tt.used, pairs.stored, tt.want)
		}
	}
}
