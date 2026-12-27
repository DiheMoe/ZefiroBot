package agent

import "testing"

func TestAMemoryRequestPointsAtTheLastAnswerOnlyWhenItWasGivenToThatSpeakerAndTheySentNothingElseToPointAt(t *testing.T) {
	const given = "给他的回答"
	for _, tt := range []struct {
		name  string
		asker string
		says  Message
		want  string
	}{
		{"their own last answer", "a", Message{}, given},
		{"an answer given to someone else", "b", Message{}, ""},
		{"a quoted picture", "a", Message{Quote: &Quote{}}, ""},
		{"a picture they sent", "a", Message{Images: []Image{{}}}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.says.SpeakerID, tt.says.Addressed, tt.says.Text = "a", true, "把这个记一下"

			r := MemoryRequestOf([]Entry{
				{Seq: 1, User: []Message{{SpeakerID: tt.asker, Addressed: true, Text: "问题"}}},
				{Seq: 2, Reply: &Reply{Text: given}},
				{Seq: 3, User: []Message{tt.says}},
			}, 3, "a")

			if len(r.Now) != 1 || r.Answer != tt.want || r.HasWithheld() != (tt.want != "") {
				t.Fatalf("request = %+v, want the answer %q", r, tt.want)
			}
		})
	}
}
