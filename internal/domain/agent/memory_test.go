package agent

import (
	"errors"
	"strings"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestCheckMemoryLimitsKeepsEachScopeWithinItsCaps(t *testing.T) {
	group := func(scope MemoryScope, n, runes int) []Memory {
		out := make([]Memory, n)
		for i := range out {
			out[i] = Memory{ID: int64(i + 1), Scope: scope, Content: strings.Repeat("字", runes)}
		}
		return out
	}
	adding := func(scope MemoryScope, runes int) Memory {
		return Memory{Scope: scope, Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"}, Content: strings.Repeat("字", runes)}
	}
	tests := []struct {
		name    string
		group   []Memory
		m       Memory
		replace int64
		want    error
	}{
		{"person memory filling both caps exactly", group(PersonMemory, 19, 30), adding(PersonMemory, 30), 0, nil},
		{"twenty-first person memory", group(PersonMemory, 20, 1), adding(PersonMemory, 1), 0, ErrMemoryFull},
		{"person memories over 600 characters", group(PersonMemory, 6, 100), adding(PersonMemory, 1), 0, ErrMemoryFull},
		{"replacing makes room", group(PersonMemory, 20, 1), adding(PersonMemory, 1), 3, nil},
		{"replacing a memory that is not among them", group(PersonMemory, 3, 1), adding(PersonMemory, 1), 99, ErrMemoryReplace},
		{"forty-first group memory", group(GroupMemory, 40, 1), adding(GroupMemory, 1), 0, ErrMemoryFull},
		{"group memories over 1500 characters", group(GroupMemory, 15, 100), adding(GroupMemory, 1), 0, ErrMemoryFull},
		{"twenty-first global memory", group(GlobalMemory, 20, 1), adding(GlobalMemory, 1), 0, ErrMemoryFull},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckMemoryLimits(tt.group, tt.m, tt.replace, false); !errors.Is(err, tt.want) {
				t.Fatalf("CheckMemoryLimits = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestTheSummaryInputLeavesOutAttachedMemories(t *testing.T) {
	e := Entry{
		Seq:       2,
		User:      []Message{{SpeakerID: "u", Text: "你好", Addressed: true}},
		Recalls:   []Recall{{Scope: PersonMemory, Subject: "u", IDs: []int64{1}, Text: "[小明｜u 的个人记忆]\n#1 希望被叫明哥"}},
		Forgotten: []int64{2},
	}
	if got := Transcript([]Entry{e}); strings.Contains(got, "明哥") || strings.Contains(got, "#2") {
		t.Fatalf("Transcript = %q, want no attached memories", got)
	}
}
