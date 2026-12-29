package task

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
)

func claim(t *testing.T, s *Service) rules.Task {
	t.Helper()
	claimed, ok, err := s.Claim(t.Context(), rules.Runner{ID: "runner", Version: "1"}, rand.Text())
	if err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}
	return claimed.Task
}

func running(t *testing.T, s *Service) rules.Task {
	t.Helper()
	queued := start(t, s, "加一个命令")
	if _, _, err := asSuperUser(t, s).Confirm(t.Context(), queued.ID); err != nil {
		t.Fatal(err)
	}
	return claim(t, s)
}

func sweepAndNotify(ctx context.Context, s *Service) {
	s.sweepOverdue(ctx)
	deliverNotices(ctx, s)
}

func deliverNotices(ctx context.Context, s *Service) {
	for len(s.notices) > 0 {
		s.deliver(ctx, <-s.notices)
	}
}

func relayed(t *testing.T, s *Service, taskID int64) rules.Message {
	t.Helper()
	msg, err := asSuperUser(t, s).Relay(t.Context(), RelayRequest{TaskID: taskID, Workspace: group, ReplyTo: "m1", Text: "先别动迁移", At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

func TestANoticeGoesOutAsSoonAsTheAnswerOrTheResultIsStored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &notices{}
		s := newService(&fakeStore{}, n)
		task := running(t, s)
		msg := relayed(t, s, task.ID)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go s.Run(ctx)
		synctest.Wait()
		stored := time.Now()

		if err := s.Answer(ctx, task.ID, msg.ID, "好的"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if replies, _ := n.sent(); len(replies) != 1 {
			t.Fatalf("replies = %q right after the answer was stored, want it sent without waiting for the next sweep", replies)
		}
		if err := s.Finish(ctx, task.ID, rules.Succeeded, rules.Result{Report: "做完了"}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if _, alerts := n.sent(); len(alerts) != 1 || !time.Now().Equal(stored) {
			t.Fatalf("alerts = %q %v after the result was stored, want the notice sent without waiting for the next sweep", alerts, time.Since(stored))
		}
	})
}

func TestHandingInAnAnswerOrAResultDoesNotWaitForTheNoticeToBeSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &notices{stuck: make(chan struct{})}
		s := newService(&fakeStore{}, n)
		task := running(t, s)
		msg := relayed(t, s, task.ID)
		ctx, stop := context.WithCancel(t.Context())
		go s.Run(ctx)
		defer func() {
			close(n.stuck)
			stop()
		}()

		handedIn := make(chan error, 2)
		go func() {
			handedIn <- s.Answer(ctx, task.ID, msg.ID, "好的")
			handedIn <- s.Finish(ctx, task.ID, rules.Succeeded, rules.Result{Report: "做完了"})
		}()
		synctest.Wait()

		if len(handedIn) != 2 {
			t.Fatalf("%d of the 2 requests returned while the platform keeps every send waiting, want both back as soon as the answer and the result are stored", len(handedIn))
		}
		for range 2 {
			if err := <-handedIn; err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestANoticeThePlatformNeverAnswersDoesNotKeepServeFromExitingInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &notices{stuck: make(chan struct{})}
		defer close(n.stuck)
		s := newService(&fakeStore{}, n)
		task := running(t, s)
		ctx, exit := context.WithCancel(t.Context())
		exited := make(chan struct{})
		go func() {
			s.Run(ctx)
			close(exited)
		}()
		if err := s.Finish(ctx, task.ID, rules.Succeeded, rules.Result{Report: "做完了"}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		exit()
		time.Sleep(20 * time.Second)
		synctest.Wait()

		select {
		case <-exited:
		default:
			t.Fatal("Run is still sending the notice 20 s after serve began to exit, want it back before the container's 30 s grace period ends")
		}
	})
}

func TestANoticeThatCouldNotBeSentIsTriedThreeTimesAndArrivesOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		// 每次尝试先发到群里，再改发私聊，两样都失败才算一次失败。
		for failures, want := range map[int]int{0: 1, 4: 1, 6: 0} {
			n := &notices{failures: failures}
			s := newService(&fakeStore{}, n)
			task := running(t, s)
			if err := s.Finish(ctx, task.ID, rules.Succeeded, rules.Result{Report: "做完了"}); err != nil {
				t.Fatal(err)
			}

			deliverNotices(ctx, s)

			if len(n.alerts) != want {
				t.Errorf("alerts after %d failed sends = %q, want %d", failures, n.alerts, want)
			}
		}
	})
}

func TestAResultSubmittedTwiceCountsOnceAndADifferentResultIsRefused(t *testing.T) {
	ctx := t.Context()
	m := &fakeStore{}
	s := newService(m, &notices{})
	task := running(t, s)
	result := rules.Result{Branch: rules.Branch(task.ID), Commits: []string{"feat: 加一个命令"}, Report: "做完了", Turns: 9}

	if err := s.Finish(ctx, task.ID, rules.Succeeded, result); err != nil {
		t.Fatal(err)
	}
	measuredAgain := result
	measuredAgain.Cost, measuredAgain.Turns, measuredAgain.Duration = 120000, 10, time.Minute
	if err := s.Finish(ctx, task.ID, rules.Succeeded, measuredAgain); err != nil {
		t.Fatalf("Finish with the same outcome and other cost, turns and duration = %v, want it accepted again", err)
	}
	changed := result
	changed.Report = "其实没做完"
	if err := s.Finish(ctx, task.ID, rules.Succeeded, changed); !errors.Is(err, rules.ErrDifferentResult) {
		t.Fatalf("Finish with other content = %v, want ErrDifferentResult", err)
	}
	if err := s.Finish(ctx, task.ID, rules.Failed, result); !errors.Is(err, rules.ErrDifferentResult) {
		t.Fatalf("Finish with another status = %v, want ErrDifferentResult", err)
	}

	if stored := m.tasks[task.ID-1]; stored.Status != rules.Succeeded || stored.Result.Report != "做完了" {
		t.Fatalf("stored task = %+v, want the first result kept", stored)
	}
}

func TestANoticeThatReachedOnlyOneOfTheSuperUsersIsNotSentAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		m, n := &fakeStore{}, &notices{groupErr: errors.New("这个群没有主动消息的权限"), unreachable: "second-openid"}
		s := New(Deps{Tasks: m, RunnerTasks: m, Notifier: n, SuperUsers: []string{superUser.ID, "second-openid"}, Logger: slog.New(slog.DiscardHandler)})
		task := running(t, s)
		if err := s.Finish(ctx, task.ID, rules.Succeeded, rules.Result{Report: "做完了"}); err != nil {
			t.Fatal(err)
		}

		deliverNotices(ctx, s)

		if len(n.alerts) != 1 || !strings.HasPrefix(n.alerts[0], superUser.ID+"|任务 1") {
			t.Fatalf("alerts = %q, want the super user who can be reached told once, not again because the other one was not", n.alerts)
		}
	})
}

func TestAnAnswerWhoseReplyIsRefusedOrTooLateIsSentAsAPrivateMessage(t *testing.T) {
	for _, replyErr := range []error{errors.New("这条消息的被动回复已经用完"), port.ErrReplyExpired} {
		ctx := t.Context()
		m, n := &fakeStore{}, &notices{replyErr: replyErr}
		s := newService(m, n)
		task := running(t, s)
		msg := relayed(t, s, task.ID)

		if err := s.Answer(ctx, task.ID, msg.ID, "好的，不动迁移"); err != nil {
			t.Fatal(err)
		}
		deliverNotices(ctx, s)

		if len(n.alerts) != 1 || n.alerts[0] != superUser.ID+"|好的，不动迁移" {
			t.Errorf("reply error %v: alerts = %q, want the answer sent to the super user privately", replyErr, n.alerts)
		}
	}
}

func TestAMessageIsOfferedUntilItIsAnsweredAndTheAnswerIsSentOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		m, n := &fakeStore{}, &notices{}
		s := newService(m, n)
		task := running(t, s)
		relay := func(replyTo string) rules.Message {
			msg, err := asSuperUser(t, s).Relay(ctx, RelayRequest{TaskID: task.ID, Workspace: group, ReplyTo: replyTo, Text: "先别动迁移", Urgent: true, At: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			return msg
		}
		early, late := relay("m1"), relay("m2")

		for range 2 {
			_, offered, err := s.Renew(ctx, m.leases[task.ID].ID)
			if err != nil || len(offered) != 2 || offered[0].Text != "先别动迁移" || !offered[0].Urgent {
				t.Fatalf("Renew = %+v, %v, want both messages every time until they are answered", offered, err)
			}
		}
		for _, answer := range []string{"好的，令牌是 sk-ant-oat01-AbC", "改主意了"} {
			if err := s.Answer(ctx, task.ID, early.ID, answer); err != nil {
				t.Fatal(err)
			}
		}
		deliverNotices(ctx, s)
		if _, offered, err := s.Renew(ctx, m.leases[task.ID].ID); err != nil || len(offered) != 1 || offered[0].ID != late.ID {
			t.Fatalf("Renew after the answer = %+v, %v, want only the unanswered one", offered, err)
		}
		if len(n.replies) != 1 || !strings.HasPrefix(n.replies[0], "g|m1|") || !strings.Contains(n.replies[0], "好的") || strings.Contains(n.replies[0], "AbC") {
			t.Fatalf("replies = %q, want one reply to m1 carrying the first answer without the token", n.replies)
		}
		if stored := m.messages[early.ID-1]; strings.Contains(stored.Answer, "AbC") {
			t.Fatalf("stored message = %+v, want the token gone", stored)
		}
	})
}

func TestATaskWhoseRunnerStoppedRenewingIsFailedAndTheSuperUsersAreToldOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		m, n := &fakeStore{}, &notices{}
		s := newService(m, n)
		kept, lost := running(t, s), running(t, s)
		unconfirmed := start(t, s, "没人确认")
		sweepAndNotify(ctx, s)

		time.Sleep(rules.LeaseTTL - time.Second)
		if _, _, err := s.Renew(ctx, m.leases[kept.ID].ID); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		sweepAndNotify(ctx, s)
		sweepAndNotify(ctx, s)

		if got := m.tasks[lost.ID-1]; got.Status != rules.Failed || !strings.Contains(got.Result.FailureText(), "Runner 失联") {
			t.Fatalf("task whose lease lapsed = %s, %q, want failed", got.Status, got.Result.FailureText())
		}
		if got := m.tasks[kept.ID-1]; got.Status != rules.Running {
			t.Fatalf("task with a renewed lease = %s, want running", got.Status)
		}
		if _, _, err := s.Renew(ctx, m.leases[lost.ID].ID); !errors.Is(err, ErrLeaseGone) {
			t.Fatalf("Renew of the lapsed lease = %v, want ErrLeaseGone", err)
		}
		if len(n.alerts) != 1 || !strings.Contains(n.alerts[0], "失败") || !strings.Contains(n.alerts[0], "Runner 失联") {
			t.Fatalf("alerts = %q, want one about the failed task", n.alerts)
		}

		time.Sleep(rules.ConfirmWindow)
		if _, _, err := s.Renew(ctx, m.leases[kept.ID].ID); err != nil {
			t.Fatalf("Renew before any sweep saw the lapsed lease = %v, want the task kept alive", err)
		}
		sweepAndNotify(ctx, s)
		if got := m.tasks[unconfirmed.ID-1]; got.Status != rules.Expired {
			t.Fatalf("unconfirmed task = %s, want expired", got.Status)
		}
		if len(n.alerts) != 1 {
			t.Fatalf("alerts = %q, want none for the expired task", n.alerts)
		}
	})
}

func TestARunnerThatOnlyRegistersCountsAsOnlineAndItsRepositoriesCanBeTargets(t *testing.T) {
	ctx := t.Context()
	s := newService(&fakeStore{}, &notices{})
	if overview, err := asSuperUser(t, s).Overview(ctx, 0, 5); err != nil || overview.RunnerOnline {
		t.Fatalf("Overview before any runner = %+v, %v, want no runner online", overview, err)
	}

	if err := s.Register(ctx, rules.Runner{ID: "runner", Version: "1", Repos: []string{"ZefiroBot"}}); err != nil {
		t.Fatal(err)
	}

	overview, err := asSuperUser(t, s).Overview(ctx, 0, 5)
	if err != nil || !overview.RunnerOnline || !slices.Equal(overview.Repos, []string{"ZefiroBot"}) {
		t.Fatalf("Overview after a runner registered = %+v, %v, want it online with its repository", overview, err)
	}
}

func TestAfterDowntimeRunnersGetALeaseTTLToRenewBeforeLapsedTasksAreFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		m, n := &fakeStore{}, &notices{}
		s := newService(m, n)
		task := running(t, s)

		time.Sleep(rules.LeaseTTL + time.Second)
		sweepAndNotify(ctx, s)
		if got := m.tasks[task.ID-1]; got.Status != rules.Running {
			t.Fatalf("task whose lease lapsed while no sweep ran = %s right after the first sweep, want running", got.Status)
		}

		time.Sleep(rules.LeaseTTL)
		sweepAndNotify(ctx, s)
		if got := m.tasks[task.ID-1]; got.Status != rules.Failed {
			t.Fatalf("task still not renewed a LeaseTTL later = %s, want failed", got.Status)
		}
	})
}

func TestAQuestionHandedInTwiceReachesTheSuperUserOnceAndADifferentOneReplacesThePendingOne(t *testing.T) {
	ctx := t.Context()
	m, n := &fakeStore{}, &notices{}
	s := newService(m, n)
	task := running(t, s)
	for _, text := range []string{"用哪张表？", "用哪张表？", "要不要删旧数据？"} {
		if err := s.Ask(ctx, task.ID, text); err != nil {
			t.Fatal(err)
		}
	}
	deliverNotices(ctx, s)

	if want := []string{"super-openid|任务 1 在等决定：用哪张表？", "super-openid|任务 1 在等决定：要不要删旧数据？"}; !slices.Equal(n.alerts, want) || !slices.Equal(m.superseded, []int64{1}) {
		t.Fatalf("alerts = %q, superseded = %v, want each question sent once and the first replaced by the second", n.alerts, m.superseded)
	}

	if err := s.Finish(ctx, task.ID, rules.Succeeded, rules.Result{Report: "做完了"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Ask(ctx, task.ID, "还在吗？"); !errors.Is(err, rules.ErrNotRunning) {
		t.Fatalf("Ask after the task finished = %v, want ErrNotRunning", err)
	}
}
