package steam

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/base64"
	"html/template"
	"slices"
	"strings"
	"sync"
	"time"
)

const downloads = 8

//go:embed logo.svg
var logo string

type look string

func lookOf(p Persona, playing bool) look {
	away := p == Away || p == Snooze
	switch {
	case playing && away:
		return "ingame away"
	case playing:
		return "ingame"
	case p == Offline:
		return "offline"
	case away:
		return "online away"
	}
	return "online"
}

type toast struct {
	Look    look
	Avatar  string
	Name    string
	Remark  string
	Verb    string
	Subject string
}

type friend struct {
	Look   look
	Avatar string
	Name   string
	Remark string
	Status string
	Played string
	Game   Game
}

type section struct {
	Title   string
	Game    Game
	Friends []friend
}

func (p Player) offline() bool {
	return p.Persona == Offline && p.Game.ID == 0
}

func friendOf(sub Subscription, now time.Time) friend {
	p := sub.Player
	f := friend{Look: lookOf(p.Persona, p.Game.ID != 0), Avatar: p.Avatar, Name: p.Name, Remark: sub.Remark, Game: p.Game, Status: p.Game.Name}
	if p.Game.ID == 0 {
		f.Status = personaLabels[p.Persona]
	}
	if !p.Since.IsZero() {
		f.Played = span(now.Sub(p.Since))
	}
	return f
}

func sectionsOf(subs []Subscription, now time.Time) []section {
	var together []section
	others, online, offline := section{Title: "其他游戏"}, section{Title: "在线"}, section{Title: "离线"}
	for _, sub := range subs {
		f := friendOf(sub, now)
		switch {
		case sub.Player.offline():
			offline.Friends = append(offline.Friends, f)
		case f.Game.ID == 0:
			online.Friends = append(online.Friends, f)
		default:
			i := slices.IndexFunc(together, func(s section) bool { return s.Game.ID == f.Game.ID })
			if i < 0 {
				i = len(together)
				together = append(together, section{Title: f.Game.Name, Game: f.Game})
			}
			together[i].Friends = append(together[i].Friends, f)
		}
	}
	slices.SortStableFunc(together, func(a, b section) int { return cmp.Compare(len(b.Friends), len(a.Friends)) })
	slices.SortStableFunc(online.Friends, func(a, b friend) int { return cmp.Compare(a.Look, b.Look) })
	var sections []section
	for _, s := range together {
		if len(s.Friends) == 1 {
			others.Friends = append(others.Friends, s.Friends[0])
		} else {
			sections = append(sections, s)
		}
	}
	for _, s := range []section{others, online, offline} {
		if len(s.Friends) > 0 {
			sections = append(sections, s)
		}
	}
	return sections
}

func friendsText(sections []section) string {
	var lines []string
	for _, s := range sections {
		for _, f := range s.Friends {
			line := label(f.Name, f.Remark) + "：" + f.Status
			if f.Played != "" {
				line += "，" + f.Played
			}
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func (s *service) toastHTML(ctx context.Context, rows []toast) string {
	want := map[string]download{}
	for _, t := range rows {
		want[t.Avatar] = s.avatar(t.Avatar, true)
	}
	return s.page(ctx, "toasts", rows, want)
}

// 渲染服务限制 HTML 的长度，所以用小的头像。
func (s *service) friendsHTML(ctx context.Context, sections []section) string {
	want := map[string]download{}
	for _, section := range sections {
		for _, f := range section.Friends {
			want[f.Avatar] = s.avatar(f.Avatar, false)
			if f.Game.Icon != "" {
				want[f.Game.Icon] = func(ctx context.Context) ([]byte, error) { return s.client.Icon(ctx, f.Game) }
			}
		}
	}
	return s.page(ctx, "friends", sections, want)
}

type download func(ctx context.Context) ([]byte, error)

func (s *service) avatar(hash string, large bool) download {
	return func(ctx context.Context) ([]byte, error) { return s.client.Avatar(ctx, hash, large) }
}

func (s *service) page(ctx context.Context, name string, data any, want map[string]download) string {
	var b strings.Builder
	err := pages.ExecuteTemplate(&b, name, struct {
		Data     any
		Pictures map[string]template.URL
		Logo     template.HTML
	}{data, s.pictures(ctx, want), template.HTML(logo)})
	if err != nil {
		panic(err)
	}
	return b.String()
}

func (s *service) pictures(ctx context.Context, want map[string]download) map[string]template.URL {
	pictures := map[string]template.URL{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, downloads)
	for hash, get := range want {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			data, err := get(ctx)
			if err != nil {
				s.logger.WarnContext(ctx, "下载 Steam 的图片失败", "error", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			pictures[hash] = template.URL("data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data))
		})
	}
	wg.Wait()
	return pictures
}

// 渲染服务要求 #zf-root 也写宽度，图片才会变窄。
var pages = template.Must(template.New("").Parse(`
{{define "style"}}<style>
*{box-sizing:border-box;margin:0}
.steam{font:15px/1.4 Inter,"Noto Sans CJK SC","Noto Color Emoji",sans-serif}
.steam .avatar{flex:none;display:flex;background:#0b0e13}
.steam .avatar span{display:block}
.steam .avatar span,.steam .icon{background-size:cover}
.steam .avatar:after{content:"";width:var(--width);background:var(--bar)}
.steam .away .avatar:after{-webkit-mask:repeating-linear-gradient(#000 0 var(--width),transparent var(--width) calc(var(--width)*2))}
.steam .ingame{--bar:#59bf40;--name:#e3ffc2;--status:#91c257}
.steam .ingame.away{--name:#8fa67a;--status:#6b8f45}
.steam .online{--bar:#4cb4ff;--name:#6dcff6;--status:#4a8ca6}
.steam .online.away{--name:#4c91ac;--status:#3b6f84}
.steam .offline{--bar:#67707b;--name:#898989;--status:#6e6e6e}
.steam .offline .avatar span{filter:brightness(.55)}
.steam .text{flex:1;min-width:0}
.steam .text div{white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.steam .name{color:var(--name)}
.steam .name i{font-style:normal;font-weight:400;color:#8b929a}
{{end}}

{{define "name"}}<div class="name">{{.Name}}{{with .Remark}} ({{.}})<i>*</i>{{end}}</div>{{end}}

{{define "toasts"}}{{template "style"}}
html,body,#zf-root{width:390px}
.toasts{position:relative;overflow:hidden;background:repeating-linear-gradient(#262a33 0,#12161d 96px)}
.toasts svg{position:absolute;left:208px;top:12px;width:263px;height:265px;opacity:.06}
.toast{--width:5px;position:relative;display:flex;align-items:center;gap:14px;height:96px;padding:0 14px}
.toast+.toast{border-top:1px solid #07080b}
.toast .avatar span{width:60px;height:60px}
.toast .text{line-height:22px}
.toast .name{font-weight:600}
.toast .verb{font-size:14px;color:#8b929a}
.toast .subject{color:var(--status)}
.toast.offline .subject{color:#898989}
</style>
<div class="steam toasts">{{.Logo}}
{{range .Data}}<div class="toast {{.Look}}"><div class="avatar"><span{{with index $.Pictures .Avatar}} style="background-image:url('{{.}}')"{{end}}></span></div><div class="text">{{template "name" .}}<div class="verb">{{.Verb}}</div><div class="subject">{{.Subject}}</div></div></div>
{{end}}</div>{{end}}

{{define "friends"}}{{template "style"}}
html,body,#zf-root{width:380px}
.friends{--width:3px;padding-bottom:6px;background:#1e2025}
.friends section+section{border-top:1px solid #2f3135}
.friends section{padding-bottom:6px}
.friends h3{display:flex;align-items:center;gap:9px;height:44px;padding:0 16px;font-size:14px;font-weight:600;color:#c2d2d1}
.friends h3 em{font-style:normal;font-weight:400;color:#67707b}
.friends .icon{flex:none;width:20px;height:20px;border-radius:2px}
.friend{display:flex;align-items:center;gap:11px;height:50px;padding:0 16px}
.friend .avatar span{width:38px;height:38px}
.friend .text{line-height:19px}
.friend .name{font-size:14px}
.friend .status{font-size:12.5px;color:var(--status)}
.friend time{font-size:12.5px;color:#67707b;font-variant-numeric:tabular-nums}
</style>
<div class="steam friends">
{{range .Data}}{{$together := .Game.ID}}<section><h3>{{if $together}}{{with index $.Pictures .Game.Icon}}<span class="icon" style="background-image:url('{{.}}')"></span>{{end}}{{end}}{{.Title}}<em>({{len .Friends}})</em></h3>
{{range .Friends}}<div class="friend {{.Look}}">{{if and .Game.ID (not $together)}}{{with index $.Pictures .Game.Icon}}<span class="icon" style="background-image:url('{{.}}')"></span>{{end}}{{end}}<div class="avatar"><span{{with index $.Pictures .Avatar}} style="background-image:url('{{.}}')"{{end}}></span></div><div class="text">{{template "name" .}}<div class="status">{{.Status}}</div></div>{{with .Played}}<time>{{.}}</time>{{end}}</div>
{{end}}</section>
{{end}}</div>{{end}}
`))
