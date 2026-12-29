package postgres_test

import (
	"os"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/steam"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/steam/postgres"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Run(m, os.Getenv("ZEFIRO_NO_DOCKER")))
}

func TestAnAccountKeepsItsStateAcrossGroupsUntilNobodyFollowsIt(t *testing.T) {
	ctx := t.Context()
	s := postgres.New(pgtest.NewDatabase(t, steam.ID, postgres.Migrations))
	account := steam.Profile{ID: 76561198000000001, Name: "riri", Avatar: "aa"}
	subscribe := func(group, remark string) {
		t.Helper()
		if err := s.Subscribe(ctx, group, remark, account); err != nil {
			t.Fatal(err)
		}
	}
	subscribe("g", "")
	now := time.Now().Truncate(time.Microsecond)
	playing := steam.Player{ID: account.ID, Name: "riri", Avatar: "bb", Persona: steam.Away, Game: steam.Game{ID: 1245620, Name: "艾尔登法环", Icon: "cc"}, Since: now.Add(-time.Hour)}
	if err := s.Record(ctx, now, []int64{account.ID}, []steam.Player{playing}); err != nil {
		t.Fatal(err)
	}
	account.Avatar = "bb"
	subscribe("h", "备注")
	subscribe("g", "老王")

	subs, err := s.InGroup(ctx, "g")
	if err != nil || len(subs) != 1 || subs[0].Remark != "老王" {
		t.Fatalf("InGroup = %+v, %v, want one subscription with the new remark", subs, err)
	}
	got := subs[0].Player
	if !got.Since.Equal(playing.Since) || !got.CheckedAt.Equal(now) || !got.LeftAt.IsZero() {
		t.Fatalf("times came back as %+v, want %+v checked at %v", got, playing, now)
	}
	got.Since, got.CheckedAt = playing.Since, playing.CheckedAt
	if got != playing {
		t.Fatalf("player came back as %+v, want %+v", got, playing)
	}

	for i, group := range []string{"g", "h"} {
		if ok, err := s.Unsubscribe(ctx, group, account.ID); err != nil || !ok {
			t.Fatalf("Unsubscribe(%s) = %v, %v, want it removed", group, ok, err)
		}
		if players, err := s.Players(ctx); err != nil || len(players) != 1-i {
			t.Fatalf("%d players after %s left, %v, want %d", len(players), group, err, 1-i)
		}
	}
}
