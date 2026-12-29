package steam

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// 背景的 logo 正好铺满 3 条。
const toastsPerImage = 3

// 先存再通知，中途退出时宁可漏掉，也不通知两次。
func (s *service) watch(ctx context.Context) error {
	ready, err := s.client.Ready(ctx)
	if err != nil || !ready {
		return err
	}
	players, err := s.subs.Players(ctx)
	if err != nil || len(players) == 0 {
		return err
	}
	ids := make([]int64, len(players))
	for i, p := range players {
		ids[i] = p.ID
	}
	sightings, err := s.sightings(ctx, ids)
	if err != nil {
		return err
	}
	now := time.Now()
	var checked []int64
	var changed []Player
	var events []Event
	var failures []error
	for _, p := range players {
		sighting, ok := sightings[p.ID]
		if !ok {
			continue
		}
		game, err := s.publicGame(ctx, p, sighting)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		next, happened := p.see(sighting, game, now)
		checked = append(checked, p.ID)
		if next != p {
			changed = append(changed, next)
		}
		events = append(events, happened...)
	}
	if err := s.subs.Record(ctx, now, checked, changed); err != nil {
		return errors.Join(append(failures, err)...)
	}
	return errors.Join(append(failures, s.notify(ctx, events))...)
}

func (s *service) sightings(ctx context.Context, ids []int64) (map[int64]Sighting, error) {
	found, err := s.client.Sightings(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]Sighting, len(found))
	for _, sighting := range found {
		byID[sighting.ID] = sighting
	}
	return byID, nil
}

// 陌生人看不到的游戏当作没有在玩，隐身的人显示为离线。
func (s *service) publicGame(ctx context.Context, p Player, sighting Sighting) (Game, error) {
	if !sighting.Visible || sighting.Persona == Offline || sighting.AppID == 0 {
		return Game{}, nil
	}
	if sighting.AppID == p.Game.ID {
		return p.Game, nil
	}
	shown, err := s.client.ShowsGame(ctx, p.ID)
	if err != nil || !shown {
		return Game{}, err
	}
	game, err := s.client.Game(ctx, sighting.AppID)
	game.Name = cmp.Or(game.Name, sighting.AppName)
	return game, err
}

func (s *service) notify(ctx context.Context, events []Event) error {
	if len(events) == 0 {
		return nil
	}
	var ids []int64
	for _, e := range events {
		ids = append(ids, e.Player.ID)
	}
	followers, err := s.subs.Followers(ctx, ids)
	if err != nil {
		return err
	}
	byGroup := map[string][]toast{}
	for _, e := range events {
		for _, f := range followers {
			if f.PlayerID == e.Player.ID {
				byGroup[f.Group] = append(byGroup[f.Group], toastOf(e, f.Remark))
			}
		}
	}
	var failures []error
	for group, toasts := range byGroup {
		for rows := range slices.Chunk(toasts, toastsPerImage) {
			err := s.messenger.Send(ctx, plugin.Outgoing{
				Workspace: plugin.Workspace{Kind: plugin.Group, ID: group},
				Text:      toastText(rows),
				HTML:      s.toastHTML(ctx, rows),
			})
			if errors.Is(err, plugin.ErrNotDelivered) {
				break
			}
			if err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

func toastOf(e Event, remark string) toast {
	t := toast{Look: lookOf(e.Player.Persona, !e.Stopped), Avatar: e.Player.Avatar, Name: e.Player.Name, Remark: remark, Verb: "正在玩", Subject: e.Game.Name}
	if e.Stopped {
		t.Verb = "不玩了"
		if e.Played > 0 {
			t.Verb = "玩了 " + span(e.Played)
		}
	}
	return t
}

func toastText(rows []toast) string {
	lines := make([]string, len(rows))
	for i, t := range rows {
		lines[i] = label(t.Name, t.Remark) + " " + t.Verb + " " + t.Subject
	}
	return strings.Join(lines, "\n")
}
