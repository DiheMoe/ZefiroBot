package agent

import (
	"encoding/json"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestCheckArgsRejectsUnknownMissingAndMistypedArgumentsAndNormalizesTheRest(t *testing.T) {
	params := []plugin.Param{
		{Name: "query", Type: plugin.ParamString, Required: true},
		{Name: "range", Type: plugin.ParamString, Enum: []string{"day", "week"}},
		{Name: "count", Type: plugin.ParamInteger},
		{Name: "ratio", Type: plugin.ParamNumber},
		{Name: "strict", Type: plugin.ParamBoolean},
	}
	tests := []struct {
		name string
		args string
		want string
	}{
		{"unknown field", `{"query":"q","extra":1}`, ""},
		{"missing required", `{"count":1}`, ""},
		{"required given as null", `{"query":null}`, ""},
		{"string given as a number", `{"query":5}`, ""},
		{"integer given as a string", `{"query":"q","count":"3"}`, ""},
		{"integer with a fraction", `{"query":"q","count":2.5}`, ""},
		{"number given as a boolean", `{"query":"q","ratio":true}`, ""},
		{"boolean given as a string", `{"query":"q","strict":"true"}`, ""},
		{"value outside the enum", `{"query":"q","range":"year"}`, ""},
		{"not an object", `["q"]`, ""},
		{"null optional counts as absent", `{"query":"q","range":null}`, `{"query":"q"}`},
		{"keys are sorted and an integral float becomes an integer", `{"strict":true,"ratio":0.5,"query":"q","count":3.0}`, `{"count":3,"query":"q","ratio":0.5,"strict":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CheckArgs(params, []byte(tt.args))
			if tt.want == "" {
				if err == nil {
					t.Fatalf("CheckArgs accepted %s as %s", tt.args, got)
				}
				return
			}
			if err != nil || string(got) != tt.want {
				t.Fatalf("CheckArgs = %s, %v, want %s", got, err, tt.want)
			}
		})
	}
}

func TestToolArgumentsWithHalfAnEmojiBecomeTextThatJSONBAccepts(t *testing.T) {
	_, uses := WithoutNUL("", []ToolUse{{Args: json.RawMessage(`{"q":"a\ud83d","r":"\uD83D\uDE00"}`)}})
	if got, want := string(uses[0].Args), "{\"q\":\"a\uFFFD\",\"r\":\"😀\"}"; got != want {
		t.Fatalf("args = %s, want %s", got, want)
	}
}

func TestAToolResultWithNULCanStillBeStored(t *testing.T) {
	if got := ClipResult("a\x00b"); got != "a\uFFFDb" {
		t.Fatalf("ClipResult = %q, want NUL replaced with U+FFFD", got)
	}
}
