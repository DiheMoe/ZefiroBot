package agent

import (
	"errors"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
)

func TestATurnIsClosedAsStoppedWhenStoppedAndOtherwiseGivenUpPastItsDeadlineOrAfterTwoTakeovers(t *testing.T) {
	asked := time.Date(2026, 12, 12, 20, 0, 0, 0, timezone.Beijing)
	said := Message{SpeakerID: "u", Text: "问题", At: asked, Addressed: true, ReplyTo: "m1"}
	answered := &Reply{Text: "回答", StopReason: StopEnd}
	turn := func(reply *Reply) []Entry {
		entries := []Entry{{Seq: 1, Start: &Start{}}, {Seq: 2, At: asked, User: []Message{said}}}
		if reply != nil {
			entries = append(entries, Entry{Seq: 3, Reply: reply})
		}
		return entries
	}
	tests := []struct {
		name      string
		entries   []Entry
		resumes   int
		stop      StopKind
		now       time.Time
		err       error
		apologize bool
		resend    bool
	}{
		{"an unanswered turn continues", turn(nil), 1, NotStopped, asked.Add(time.Minute), nil, false, false},
		{"a logged answer is resent", turn(answered), 1, NotStopped, asked.Add(time.Minute), nil, false, true},
		{"past the reply deadline", turn(nil), 0, NotStopped, asked.Add(59 * time.Minute), ErrPastTurnDeadline, false, false},
		{"after two takeovers with time left", turn(answered), 2, NotStopped, asked.Add(time.Minute), ErrTooManyResumes, true, false},
		{"after two takeovers past the deadline", turn(nil), 2, NotStopped, asked.Add(time.Hour), ErrTooManyResumes, false, false},
		{"a stopped turn after two takeovers past the deadline", turn(answered), 2, ResetStop, asked.Add(time.Hour), nil, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resume(tt.entries, 2, tt.resumes, tt.stop, time.Hour, tt.now)
			resend := err == nil && got.Stop == NotStopped && got.Answer != nil
			if !errors.Is(err, tt.err) || got.Stop != tt.stop && err == nil || got.Apologize != tt.apologize || resend != tt.resend {
				t.Fatalf("Resume = %+v, %v, want error %v, stop %v, apologize %v, resend %v", got, err, tt.err, tt.stop, tt.apologize, tt.resend)
			}
		})
	}
}
