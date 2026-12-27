package postgres_test

import (
	"errors"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/lottery"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/lottery/postgres"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Run(m, os.Getenv("ZEFIRO_NO_DOCKER")))
}

func newLotteries(t *testing.T) (*postgres.Lotteries, *pgxpool.Pool) {
	pool := pgtest.NewDatabase(t, "lottery", postgres.Migrations)
	return postgres.New(pool), pool
}

var (
	group     = plugin.Workspace{Kind: plugin.Group, ID: "g"}
	other     = plugin.Workspace{Kind: plugin.Group, ID: "h"}
	oneWinner = lottery.Lottery{Places: 1, Seed: "0123456789abcdef0123456789abcdef"}
)

func join(t *testing.T, s *postgres.Lotteries, workspace plugin.Workspace, openid string) {
	t.Helper()
	if _, _, err := s.Join(t.Context(), workspace, openid); err != nil {
		t.Fatal(err)
	}
}

func TestASecondRunningLotteryInTheSameWorkspaceIsRefused(t *testing.T) {
	s, _ := newLotteries(t)
	const n = 5
	var created, refused atomic.Int32
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			switch err := s.Create(t.Context(), group, oneWinner); {
			case err == nil:
				created.Add(1)
			case errors.Is(err, lottery.ErrRunning):
				refused.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if created.Load() != 1 || refused.Load() != n-1 {
		t.Fatalf("created %d lotteries and refused %d, want 1 and %d", created.Load(), refused.Load(), n-1)
	}
	if err := s.Create(t.Context(), other, oneWinner); err != nil {
		t.Fatalf("creating a lottery in another group = %v, want it created", err)
	}
}

func TestJoiningTwiceCountsOnceAndPeopleJoiningTogetherAreToldTheirOwnNumbersOnTheList(t *testing.T) {
	s, _ := newLotteries(t)
	if err := s.Create(t.Context(), group, oneWinner); err != nil {
		t.Fatal(err)
	}
	const people = 5
	var joined atomic.Int32
	var numbers [people][2]int
	var wg sync.WaitGroup
	for i := range people {
		for attempt := range 2 {
			wg.Go(func() {
				number, ok, err := s.Join(t.Context(), group, strconv.Itoa(i))
				if err != nil {
					t.Errorf("join = %v", err)
				}
				if ok {
					joined.Add(1)
				}
				numbers[i][attempt] = number
			})
		}
	}
	wg.Wait()
	if joined.Load() != people {
		t.Fatalf("%d joins by %d people were new, want one each", joined.Load(), people)
	}
	_, list, _, err := s.Draw(t.Context(), group, func(l lottery.Lottery, participants []string) ([]string, error) {
		return lottery.Pick(l, participants), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, told := range numbers {
		if want := slices.Index(list, strconv.Itoa(i)) + 1; told != [2]int{want, want} {
			t.Errorf("user %d was told numbers %v, want %d twice, as on the list %q", i, told, want, list)
		}
	}
}

func TestALotteryIsDrawnOnceAmongThoseWhoJoinedBeforeTheDrawAndTheLastWinnersAreFromTheLatestDraw(t *testing.T) {
	s, pool := newLotteries(t)
	ctx := t.Context()
	keyboard := lottery.Lottery{Prize: "键盘", Places: 3, Seed: "fedcba9876543210fedcba9876543210"}
	if err := s.Create(ctx, group, keyboard); err != nil {
		t.Fatal(err)
	}
	if err := s.Create(ctx, other, oneWinner); err != nil {
		t.Fatal(err)
	}
	join(t, s, group, "a")
	join(t, s, group, "b")
	join(t, s, other, "c")

	const n = 5
	var arrived, finished atomic.Int32
	var mu sync.Mutex
	var offered [][]string
	var drawn lottery.Lottery
	var listed, won []string
	var draws, ended atomic.Int32
	late := make(chan error, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			l, participants, winners, err := s.Draw(ctx, group, func(running lottery.Lottery, participants []string) ([]string, error) {
				mu.Lock()
				offered = append(offered, slices.Sorted(slices.Values(participants)))
				mu.Unlock()
				go func() {
					_, _, err := s.Join(ctx, group, "late")
					late <- err
				}()
				arrived.Add(1)
				pgtest.WaitForLockWaiters(t, pool, func(waiting int) bool { return int(arrived.Load()+finished.Load())+waiting >= n })
				if running != keyboard {
					t.Errorf("lottery offered to pick = %+v, want %+v", running, keyboard)
				}
				return lottery.Pick(running, participants), nil
			})
			finished.Add(1)
			switch {
			case err == nil:
				draws.Add(1)
				mu.Lock()
				drawn, listed, won = l, participants, winners
				mu.Unlock()
			case errors.Is(err, lottery.ErrNotRunning):
				ended.Add(1)
			default:
				t.Errorf("draw = %q, %v", winners, err)
			}
		})
	}
	wg.Wait()
	if draws.Load() != 1 || ended.Load() != n-1 {
		t.Fatalf("%d draws picked winners and %d found the lottery ended, want 1 and %d", draws.Load(), ended.Load(), n-1)
	}
	if len(offered) != 1 || !slices.Equal(offered[0], []string{"a", "b"}) {
		t.Fatalf("participants offered to pick = %q, want [a b] once", offered)
	}
	if drawn != keyboard || !slices.Equal(slices.Sorted(slices.Values(listed)), []string{"a", "b"}) || !slices.Equal(slices.Sorted(slices.Values(won)), []string{"a", "b"}) {
		t.Fatalf("draw = %+v, %q, %q, want the lottery with its seed, both participants, and both as winners because they are fewer than the 3 places", drawn, listed, won)
	}
	if err := <-late; !errors.Is(err, lottery.ErrNotRunning) {
		t.Fatalf("join during the draw = %v, want ErrNotRunning", err)
	}
	if _, _, err := s.Join(ctx, group, "after"); !errors.Is(err, lottery.ErrNotRunning) {
		t.Fatalf("join after the draw = %v, want ErrNotRunning", err)
	}
	var kept int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM lottery.participants p JOIN lottery.lotteries l ON l.id = p.lottery_id WHERE l.drawn").Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("participants kept after the draw = %d, %v, want 0", kept, err)
	}
	if winners, err := s.LastWinners(ctx, group); err != nil || !slices.Equal(slices.Sorted(slices.Values(winners)), []string{"a", "b"}) {
		t.Fatalf("last winners = %q, %v, want [a b]", winners, err)
	}
	if winners, err := s.LastWinners(ctx, other); err != nil || len(winners) != 0 {
		t.Fatalf("last winners in a group that never drew = %q, %v, want none", winners, err)
	}
	if _, count, err := s.Running(ctx, other); err != nil || count != 1 {
		t.Fatalf("count in the other group = %d, %v, want its lottery untouched with 1 participant", count, err)
	}

	if err := s.Create(ctx, group, lottery.Lottery{Places: 2}); err != nil {
		t.Fatalf("creating a new lottery after the draw = %v, want it created", err)
	}
	if _, count, err := s.Running(ctx, group); err != nil || count != 0 {
		t.Fatalf("count in the new lottery = %d, %v, want 0", count, err)
	}
	for _, u := range []string{"x", "y", "z"} {
		join(t, s, group, u)
	}
	_, _, won, err := s.Draw(ctx, group, func(l lottery.Lottery, participants []string) ([]string, error) {
		return lottery.Pick(l, participants), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if winners, err := s.LastWinners(ctx, group); err != nil || !slices.Equal(slices.Sorted(slices.Values(winners)), slices.Sorted(slices.Values(won))) {
		t.Fatalf("last winners = %q, %v, want %q", winners, err, won)
	}
}
