package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func runningTask(t *testing.T, s *Tasks, leaseID string) task.Task {
	t.Helper()
	addTask(t, s, task.Queued, "")
	claimed, ok := claim(t, s, leaseID, taskNow.Add(task.LeaseTTL))
	if !ok {
		t.Fatal("no task to claim")
	}
	return claimed
}

func ask(s *Tasks, owner task.Task, text string) (task.Question, bool, error) {
	return s.AskTaskQuestion(context.Background(), owner.ID, func(t task.Task, pending task.Question) (task.Question, bool, error) {
		return t.Ask(text, pending, taskNow)
	})
}

func answerTo(s *Tasks, taskID, questionID int64, text string) error {
	return s.AnswerTaskQuestion(context.Background(), taskID, questionID, plugin.PrivateWorkspace("root"), func(current task.Task, q task.Question) (task.Question, error) {
		return current.Answer(q, text, taskNow)
	})
}

func TestAQuestionSentAgainIsStoredOnceAndATaskThatIsNotRunningCannotAsk(t *testing.T) {
	s := newTasks(t)
	owner := runningTask(t, s, "lease-owner-0000")

	asked, created, err := ask(s, owner, "用哪张表？")
	if err != nil || !created || asked.ID == 0 || asked.TaskID != owner.ID {
		t.Fatalf("first ask = %+v, %v, %v", asked, created, err)
	}
	if again, created, err := ask(s, owner, "用哪张表？"); err != nil || created {
		t.Fatalf("ask resent = %+v, %v, %v, want nothing stored", again, created, err)
	}
	if pending, ok, err := s.UnansweredTaskQuestion(context.Background(), owner.ID); err != nil || !ok || pending.ID != asked.ID {
		t.Fatalf("unanswered question = %+v, %v, %v, want question %d unchanged", pending, ok, err, asked.ID)
	}

	waiting := addTask(t, s, task.Queued, "")
	if _, _, err := ask(s, waiting, "还没开始就问"); !errors.Is(err, task.ErrNotRunning) {
		t.Fatalf("question of a queued task = %v, want ErrNotRunning", err)
	}
}

func TestAnAnswerReachesTheRunnerOnceAndLetsTheTaskAskAgain(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	owner := runningTask(t, s, "lease-owner-0000")
	first, _, err := ask(s, owner, "用哪张表？")
	if err != nil {
		t.Fatal(err)
	}

	if err := answerTo(s, owner.ID, first.ID, "用新表"); err != nil {
		t.Fatal(err)
	}
	if err := answerTo(s, owner.ID, first.ID, "用新表"); !errors.Is(err, task.ErrNoQuestion) {
		t.Fatalf("second answer to the same question = %v, want ErrNoQuestion", err)
	}
	if _, created, err := ask(s, owner, "要不要删旧数据？"); err != nil || !created {
		t.Fatalf("next question after the answer = %v, %v, want it stored", created, err)
	}
	if err := answerTo(s, owner.ID, 0, "不删"); err != nil {
		t.Fatalf("answer to the pending question = %v", err)
	}

	msgs, err := s.UnansweredTaskMessages(ctx, owner.ID)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("messages = %+v, %v, want both answers", msgs, err)
	}
	for i, want := range []string{"用新表", "不删"} {
		if m := msgs[i]; m.Source != task.SourceUser || m.Text != want || m.ReplyTo != "" {
			t.Fatalf("message %d = %+v, want the decision %q", i, m, want)
		}
	}
	if _, ok, err := s.AnswerTaskMessage(ctx, owner.ID, msgs[0].ID, "收到", taskNow); err != nil || ok {
		t.Fatalf("answer to an answer = %v, %v, want it ignored because only relayed messages take answers", ok, err)
	}
	if pending, ok, err := s.UnansweredTaskQuestion(ctx, owner.ID); err != nil || ok {
		t.Fatalf("unanswered question = %+v, %v, %v, want none", pending, ok, err)
	}
}

func TestADifferentQuestionSupersedesThePendingOneWhichCanNoLongerBeAnswered(t *testing.T) {
	ctx := context.Background()
	s := newTasks(t)
	owner := runningTask(t, s, "lease-owner-0000")
	first, _, err := ask(s, owner, "用哪张表？")
	if err != nil {
		t.Fatal(err)
	}

	second, created, err := ask(s, owner, "要不要删旧数据？")
	if err != nil || !created || second.ID == first.ID {
		t.Fatalf("a different question while %d is pending = %+v, %v, %v, want it stored as a new question", first.ID, second, created, err)
	}
	if err := answerTo(s, owner.ID, first.ID, "用新表"); !errors.Is(err, task.ErrSuperseded) {
		t.Fatalf("answer to the superseded question = %v, want ErrSuperseded", err)
	}
	if pending, ok, err := s.UnansweredTaskQuestion(ctx, owner.ID); err != nil || !ok || pending.ID != second.ID {
		t.Fatalf("unanswered question = %+v, %v, %v, want only the new one", pending, ok, err)
	}
	if err := answerTo(s, owner.ID, 0, "不删"); err != nil {
		t.Fatal(err)
	}
	if msgs, err := s.UnansweredTaskMessages(ctx, owner.ID); err != nil || len(msgs) != 1 || msgs[0].Text != "不删" {
		t.Fatalf("messages = %+v, %v, want only the answer to the new question", msgs, err)
	}
}
