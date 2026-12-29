package steam

import (
	"fmt"
	"time"
)

// 数值和 Steam 接口的 personastate 一样。
type Persona int

const (
	Offline Persona = iota
	Online
	Busy
	Away
	Snooze
	LookingToTrade
	LookingToPlay
)

var personaLabels = map[Persona]string{
	Offline:        "离线",
	Online:         "在线",
	Busy:           "忙碌",
	Away:           "离开",
	Snooze:         "打盹",
	LookingToTrade: "想交易",
	LookingToPlay:  "想玩游戏",
}

var personaKeys = map[Persona]string{
	Offline:        "offline",
	Online:         "online",
	Busy:           "busy",
	Away:           "away",
	Snooze:         "snooze",
	LookingToTrade: "looking_to_trade",
	LookingToPlay:  "looking_to_play",
}

type Game struct {
	ID   int64
	Name string
	Icon string
}

// Since 是零值时不知道什么时候开始玩的。
// LeftAt 不是零值时已经退出 Game，但还没有当作不玩。
type Player struct {
	ID        int64
	Name      string
	Avatar    string
	Persona   Persona
	Game      Game
	Since     time.Time
	LeftAt    time.Time
	CheckedAt time.Time
}

// 玩非 Steam 游戏时 AppID 是 0。
type Sighting struct {
	ID      int64
	Name    string
	Avatar  string
	Persona Persona
	Visible bool
	AppID   int64
	AppName string
}

type Event struct {
	Player  Player
	Game    Game
	Stopped bool
	Played  time.Duration
}

const (
	// 掉线重连时会有一两分钟不在游戏里。
	leaveGrace   = 3 * time.Minute
	worthTelling = 10 * time.Minute
	// 太久没有查到时，不知道变化是什么时候发生的，所以不通知。
	staleAfter = 10 * time.Minute
)

// game 是陌生人也看得到的游戏，可能和 s.AppID 不一样。
func (p Player) see(s Sighting, game Game, now time.Time) (Player, []Event) {
	next := p
	next.Name, next.Avatar = s.Name, s.Avatar
	if !s.Visible {
		next.Persona, next.Game, next.Since, next.LeftAt = Offline, Game{}, time.Time{}, time.Time{}
		return next, nil
	}
	next.Persona = s.Persona
	fresh := !p.stale(now)
	if p.Game.ID != 0 && game.ID == p.Game.ID {
		next.LeftAt = time.Time{}
		return next, nil
	}
	if p.Game.ID != 0 && game.ID == 0 && fresh {
		if next.LeftAt.IsZero() {
			next.LeftAt = now
		}
		if now.Sub(next.LeftAt) < leaveGrace {
			return next, nil
		}
	}
	left := next.LeftAt
	if left.IsZero() {
		left = now
	}
	next.Game, next.Since, next.LeftAt = game, time.Time{}, time.Time{}
	if !fresh {
		return next, nil
	}
	var events []Event
	if p.Game.ID != 0 {
		stopped := Event{Player: next, Game: p.Game, Stopped: true}
		if !p.Since.IsZero() {
			stopped.Played = left.Sub(p.Since)
		}
		if p.Since.IsZero() || stopped.Played >= worthTelling {
			events = append(events, stopped)
		}
	}
	if game.ID != 0 {
		next.Since = now
		events = append(events, Event{Player: next, Game: game})
	}
	return next, events
}

func (p Player) stale(now time.Time) bool {
	return now.Sub(p.CheckedAt) > staleAfter
}

func span(d time.Duration) string {
	hours, minutes := int(d.Hours()), int(d.Minutes())%60
	switch {
	case hours == 0:
		return fmt.Sprintf("%d 分钟", max(minutes, 1))
	case minutes == 0:
		return fmt.Sprintf("%d 小时", hours)
	}
	return fmt.Sprintf("%d 小时 %d 分钟", hours, minutes)
}
