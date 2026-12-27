package postgres_test

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/reminder"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/reminder/postgres"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Run(m, os.Getenv("ZEFIRO_NO_DOCKER")))
}

var (
	group = plugin.Workspace{Kind: plugin.Group, ID: "g"}
	other = plugin.Workspace{Kind: plugin.Group, ID: "h"}
)

func active(workspace plugin.Workspace, creator, content string, repeat reminder.Repeat, at time.Time) reminder.Reminder {
	return reminder.Reminder{Workspace: workspace, Creator: creator, Content: content, Repeat: repeat, FirstAt: at, NextAt: at, ReplyTo: "m1", ReplyAt: at, Status: reminder.Active}
}

func add(t *testing.T, s *postgres.Reminders, r reminder.Reminder) int64 {
	t.Helper()
	id, err := s.Add(t.Context(), r, func([]reminder.Reminder, int) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func contents(rs []reminder.Reminder) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Content)
	}
	return out
}

func TestRemindersAreSavedListedAndClaimedOnceWhenDue(t *testing.T) {
	ctx := t.Context()
	s := postgres.New(pgtest.NewDatabase(t, "reminder", postgres.Migrations))
	now := time.Now().Truncate(time.Microsecond)
	meeting := add(t, s, active(group, "a", "开会", reminder.Once, now.Add(-time.Minute)))
	daily := add(t, s, active(group, "a", "喝水", reminder.Daily, now.Add(-2*time.Minute)))
	add(t, s, active(group, "b", "交周报", reminder.Once, now.Add(time.Hour)))
	add(t, s, active(other, "c", "别的群", reminder.Once, now.Add(-3*time.Minute)))
	targeted := active(group, "b", "出来吃饭", reminder.Weekly, now.Add(2*time.Hour))
	targeted.Targets = []string{"x", "y"}
	add(t, s, targeted)

	listed, err := s.List(ctx, group, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := contents(listed), []string{"喝水", "开会", "交周报", "出来吃饭"}; !slices.Equal(got, want) {
		t.Fatalf("listed %q, want the group's reminders by next time %q", got, want)
	}
	if r := listed[3]; !slices.Equal(r.Targets, []string{"x", "y"}) || r.Repeat != reminder.Weekly || !r.NextAt.Equal(targeted.NextAt) || r.Creator != "b" {
		t.Fatalf("stored reminder came back as %+v, want %+v", r, targeted)
	}

	due := []string{"别的群", "喝水", "开会"}
	for i := range 30 {
		at := now.Add(-time.Duration(i) * time.Second)
		r := active(plugin.PrivateWorkspace(strconv.Itoa(i)), strconv.Itoa(i), fmt.Sprintf("私聊 %02d", i), reminder.Once, at)
		add(t, s, r)
		due = append(due, r.Content)
	}
	slices.Sort(due)
	var mu sync.Mutex
	var claimed []string
	var claiming sync.WaitGroup
	for range 8 {
		claiming.Go(func() {
			for {
				r, ok, err := s.Claim(ctx, now, func(r reminder.Reminder) reminder.Reminder {
					r.Status = reminder.Done
					if r.Repeat != reminder.Once {
						r.Status, r.NextAt = reminder.Active, r.NextAt.AddDate(0, 0, 1)
					}
					return r
				})
				if err != nil {
					t.Error(err)
				}
				if !ok {
					return
				}
				mu.Lock()
				claimed = append(claimed, r.Content)
				mu.Unlock()
			}
		})
	}
	claiming.Wait()
	slices.Sort(claimed)
	if !slices.Equal(claimed, due) {
		t.Fatalf("eight replicas claimed %q, want each due reminder exactly once %q", claimed, due)
	}

	if changed, err := s.SetStatus(ctx, daily, reminder.Done, reminder.Canceled, ""); err != nil || changed {
		t.Fatalf("changing an active reminder from done = %v, %v, want no change", changed, err)
	}
	if changed, err := s.SetStatus(ctx, daily, reminder.Active, reminder.Canceled, ""); err != nil || !changed {
		t.Fatalf("canceling the active daily reminder = %v, %v, want it changed", changed, err)
	}
	if changed, err := s.SetStatus(ctx, meeting, reminder.Done, reminder.Failed, "平台拒收：主动消息失败, 无权限"); err != nil || !changed {
		t.Fatalf("marking the sent one-time reminder failed = %v, %v, want it changed", changed, err)
	}
	listed, err = s.List(ctx, group, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := contents(listed), []string{"开会", "交周报", "出来吃饭"}; !slices.Equal(got, want) || listed[0].Failure != "平台拒收：主动消息失败, 无权限" {
		t.Fatalf("listed %q with the first failing for %q, want the failed one-time reminder and the active ones %q", got, listed[0].Failure, want)
	}
	listed, err = s.List(ctx, group, now)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := contents(listed), []string{"交周报", "出来吃饭"}; !slices.Equal(got, want) {
		t.Fatalf("listed %q, want a one-time reminder that failed before failedSince left out %q", got, want)
	}
	if _, ok, err := s.Get(ctx, other, daily); err != nil || ok {
		t.Fatalf("getting a reminder from another workspace = %v, %v, want not found", ok, err)
	}
}

func TestADueReminderThatCannotBeReadIsSetAsideSoTheOthersAreStillClaimedAndListed(t *testing.T) {
	s := postgres.New(pgtest.NewDatabase(t, "reminder", postgres.Migrations))
	now := time.Now().Truncate(time.Microsecond)
	add(t, s, active(group, "a", "读不出来", "hourly", now.Add(-2*time.Minute)))
	add(t, s, active(group, "b", "开会", reminder.Weekly, now.Add(-time.Minute)))
	unchanged := func(r reminder.Reminder) reminder.Reminder { return r }

	if _, ok, err := s.Claim(t.Context(), now, unchanged); ok || !errors.Is(err, reminder.ErrUnreadable) {
		t.Fatalf("claiming the unreadable reminder = %v, %v, want ErrUnreadable", ok, err)
	}
	if r, ok, err := s.Claim(t.Context(), now, unchanged); err != nil || !ok || r.Content != "开会" {
		t.Fatalf("the next claim = %q, %v, %v, want the readable reminder", r.Content, ok, err)
	}
	if listed, err := s.List(t.Context(), group, now.Add(-time.Hour)); err != nil || !slices.Equal(contents(listed), []string{"开会"}) {
		t.Fatalf("listed %q, %v, want the readable reminder", contents(listed), err)
	}
}

func TestAReminderIsAdmittedByTheActiveOnesOfItsCreatorAndItsWorkspace(t *testing.T) {
	s := postgres.New(pgtest.NewDatabase(t, "reminder", postgres.Migrations))
	at := time.Now().Truncate(time.Microsecond)
	targeted := active(group, "a", "出来吃饭", reminder.Weekly, at)
	targeted.Targets = []string{"x", "y"}
	add(t, s, targeted)
	add(t, s, active(other, "a", "别的群", reminder.Once, at))
	add(t, s, active(group, "b", "别人的", reminder.Once, at))
	canceled := add(t, s, active(group, "a", "删掉的", reminder.Once, at))
	if _, err := s.SetStatus(t.Context(), canceled, reminder.Active, reminder.Canceled, ""); err != nil {
		t.Fatal(err)
	}

	refused := errors.New("refused")
	var byCreator []reminder.Reminder
	var inWorkspace int
	_, err := s.Add(t.Context(), active(group, "a", "新的", reminder.Once, at), func(rs []reminder.Reminder, n int) error {
		byCreator, inWorkspace = rs, n
		return refused
	})

	if !errors.Is(err, refused) || inWorkspace != 2 || !slices.Equal(contents(byCreator), []string{"出来吃饭", "别的群"}) {
		t.Fatalf("admit got %q and %d in the workspace, and Add = %v, want the two active ones of a in every group, 2 in the group and the refusal", contents(byCreator), inWorkspace, err)
	}
	if r := byCreator[0]; r.Workspace != group || r.Creator != "a" || !slices.Equal(r.Targets, targeted.Targets) || r.Repeat != reminder.Weekly || !r.FirstAt.Equal(at) {
		t.Fatalf("admit got %+v, want %+v", r, targeted)
	}
	if listed, err := s.List(t.Context(), group, at); err != nil || slices.Contains(contents(listed), "新的") {
		t.Fatalf("listed %q, %v, want the refused reminder left out", contents(listed), err)
	}
}

func TestRemindersSetConcurrentlyAreAdmittedOneAfterAnother(t *testing.T) {
	s := postgres.New(pgtest.NewDatabase(t, "reminder", postgres.Migrations))
	const limit = 3
	refused := errors.New("refused")
	var adding sync.WaitGroup
	for i := range 8 {
		adding.Go(func() {
			_, err := s.Add(t.Context(), active(group, "a", strconv.Itoa(i), reminder.Once, time.Now()), func(byCreator []reminder.Reminder, _ int) error {
				if len(byCreator) >= limit {
					return refused
				}
				return nil
			})
			if err != nil && !errors.Is(err, refused) {
				t.Error(err)
			}
		})
	}
	adding.Wait()
	if listed, err := s.List(t.Context(), group, time.Now()); err != nil || len(listed) != limit {
		t.Fatalf("%d reminders stored, %v, want %d", len(listed), err, limit)
	}
}
