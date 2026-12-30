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
.steam .avatar{flex:none;display:flex}
.steam .avatar span{display:block;background-color:#0b0e13}
.steam .avatar span,.steam .icon{background-size:cover}
.steam .avatar:after{content:"";width:var(--width);background:var(--bar)}
.steam .away .avatar:after{opacity:.75;-webkit-mask:repeating-linear-gradient(#000 0 var(--width),transparent var(--width) calc(var(--width)*2))}
.steam .ingame{--bar:#a1f410;--name:#e3ffc2;--status:#91c257}
.steam .ingame.away{--status:#62813b}
.steam .online{--bar:#6dcff6;--name:#6dcff6;--status:#4c91ac}
.steam .online.away{--name:#47788f;--status:#365868}
.steam .offline{--name:#a0a0a0;--status:#6e6e6e}
.steam .offline .avatar span{opacity:.6}
.steam .text{flex:1;min-width:0}
.steam .text div{white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.steam .name{font-weight:500;color:var(--name)}
.steam .name i{font-style:normal;font-weight:400;color:#8b929a}
{{end}}

{{define "name"}}{{.Name}}{{with .Remark}} ({{.}})<i>*</i>{{end}}{{end}}

{{define "picture"}}{{with .}} style="background-image:url('{{.}}')"{{end}}{{end}}

{{define "toasts"}}{{template "style"}}
html,body,#zf-root{width:390px}
.toasts{position:relative;overflow:hidden;background:repeating-linear-gradient(#0e141b00 0,#0e141b 96px),linear-gradient(90deg,#24272f,#151a21)}
.toasts svg{position:absolute;left:207px;top:15px;width:262px;height:263px;opacity:.03}
.toasts:has(.toast:only-of-type) svg{top:-81px}
.toast{--width:5px;position:relative;display:flex;align-items:center;gap:16px;height:96px;padding:0 14px}
.toast+.toast{border-top:1px solid #07080b}
.toast.ingame{--bar:#59bf40}
.toast .avatar span{width:60px;height:60px}
.toast .text{line-height:22px}
.toast .name{font-size:16px}
.toast .verb{color:#969696}
.toast .subject{color:var(--status)}
</style>
<div class="steam toasts">{{.Logo}}
{{range .Data}}<div class="toast {{.Look}}"><div class="avatar"><span{{template "picture" index $.Pictures .Avatar}}></span></div><div class="text"><div class="name">{{template "name" .}}</div><div class="verb">{{.Verb}}</div><div class="subject">{{.Subject}}</div></div></div>
{{end}}</div>{{end}}

{{define "friends"}}{{template "style"}}
html,body,#zf-root{width:380px}
.friends{--width:3px;padding-bottom:8px;background:#1d1f24}
.friends section{padding-bottom:5px}
.friends section+section{border-top:1px solid #3c3d41}
.friends h3{display:flex;align-items:center;gap:13px;height:48px;padding:0 19px;font-size:16px;font-weight:500;color:#c3d3d2}
.friends h3 em{margin-left:-7px;font-style:normal;font-weight:400;color:#676666}
.friends .icon{flex:none;width:27px;height:27px;border-radius:2px}
.friend{display:flex;align-items:center;gap:11px;height:54px;padding:0 19px}
.friend .avatar{gap:1px;box-shadow:0 0 8px #0006}
.friend .avatar span{width:38px;height:38px}
.friend .text{line-height:20px}
.friend .name{font-size:16px}
.friend .name sup{font-size:9px;line-height:0;vertical-align:3px}
.friend:not(.away) sup{display:none}
.friend .status{font-size:14px;color:var(--status)}
.friend time{font-size:13px;color:#6e6e6e;font-variant-numeric:tabular-nums}
</style>
<div class="steam friends">
{{range .Data}}{{$together := .Game.ID}}<section><h3>{{if $together}}{{with index $.Pictures .Game.Icon}}<span class="icon"{{template "picture" .}}></span>{{end}}{{end}}{{.Title}}{{if not (index .Friends 0).Game.ID}}<em>({{len .Friends}})</em>{{end}}</h3>
{{range .Friends}}<div class="friend {{.Look}}">{{if .Game.ID}}<span class="icon"{{if not $together}}{{template "picture" index $.Pictures .Game.Icon}}{{end}}></span>{{end}}<div class="avatar"><span{{template "picture" index $.Pictures .Avatar}}></span></div><div class="text"><div class="name">{{template "name" .}} <sup>z<sup>z<sup>z</sup></sup></sup></div><div class="status">{{.Status}}</div></div>{{with .Played}}<time>{{.}}</time>{{end}}</div>
{{end}}</section>
{{end}}</div>{{end}}
`))
