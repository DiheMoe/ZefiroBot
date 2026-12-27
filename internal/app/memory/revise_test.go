package memory

import (
	"slices"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestARevisionChangesOnlyTheMemoriesItsSpeakerMayManage(t *testing.T) {
	private := plugin.PrivateWorkspace(member.ID)
	before := []agentrules.Memory{
		{ID: 1, Scope: agentrules.PersonMemory, Workspace: group, Subject: member.ID, Content: "周五有空"},
		{ID: 2, Scope: agentrules.PersonMemory, Workspace: group, Subject: "other-openid", Content: "别人的"},
		{ID: 3, Scope: agentrules.GroupMemory, Workspace: group, Content: "群规"},
		{ID: 4, Scope: agentrules.GlobalMemory, Content: "全局"},
	}
	for _, tt := range []struct {
		name   string
		in     plugin.Workspace
		by     plugin.Actor
		output string
		want   []string
	}{
		{"a member corrects their own", group, member, `{"save":[{"scope":"person","content":"周六有空","replace":1}]}`, []string{"别人的", "群规", "全局", "周六有空"}},
		{"a correction that also drops the old one", group, member, `{"save":[{"scope":"person","content":"周六有空","replace":1}],"forget":[1]}`, []string{"别人的", "群规", "全局", "周六有空"}},
		{"one memory split into two", group, member, `{"save":[{"scope":"person","content":"周六有空","replace":1},{"scope":"person","content":"周日没空","replace":1}]}`, []string{"别人的", "群规", "全局", "周六有空", "周日没空"}},
		{"a member drops their own", group, member, `{"forget":[1]}`, []string{"别人的", "群规", "全局"}},
		{"a member touches everything else", group, member, `{"save":[{"scope":"person","content":"x","replace":2},{"scope":"workspace","content":"x"},{"scope":"global","content":"x"}],"forget":[2,3,4]}`, []string{"周五有空", "别人的", "群规", "全局"}},
		{"an admin changes the group", group, admin, `{"save":[{"scope":"workspace","content":"新群规","replace":3},{"scope":"global","content":"x"}],"forget":[1,4]}`, []string{"周五有空", "别人的", "全局", "新群规"}},
		{"a group memory from a private chat", private, member, `{"save":[{"scope":"workspace","content":"x"}],"forget":[3]}`, []string{"周五有空", "别人的", "群规", "全局"}},
		{"a super user changes the global ones", group, superUser, `{"save":[{"scope":"global","content":"新全局"}],"forget":[4]}`, []string{"周五有空", "别人的", "群规", "新全局"}},
		{"a phone number with extra spaces", group, member, `{"save":[{"scope":"person","content":"电话 138  1234  5678"}]}`, []string{"周五有空", "别人的", "群规", "全局"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newFakeStore()
			m.memories, m.lastMemoryID = slices.Clone(before), 4
			s := newService(m, &fakeLLM{respond: func(port.LLMRequest) (port.LLMResponse, error) { return answer(tt.output), nil }})
			request := agentrules.MemoryRequest{Now: []agentrules.Said{{SpeakerID: tt.by.ID, Nickname: "小明", At: time.Now(), Text: "改一下"}}}

			if _, err := s.Revise(t.Context(), tt.in, tt.by, request); err != nil {
				t.Fatal(err)
			}

			var got []string
			for _, g := range m.memories {
				got = append(got, g.Content)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("memories = %q, want %q", got, tt.want)
			}
		})
	}
}
