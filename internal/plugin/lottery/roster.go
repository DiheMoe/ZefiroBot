package lottery

import (
	"fmt"
	"html/template"
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type roster []string

// id 必须在名单里。
func (r roster) number(id string) int {
	return slices.Index(r, id) + 1
}

type rosterEntry struct {
	Number   int
	Nickname string
	ID       string
}

func (r roster) entries(nicknames map[string]string) []rosterEntry {
	entries := make([]rosterEntry, len(r))
	for i, id := range r {
		entries[i] = rosterEntry{Number: i + 1, Nickname: nicknames[id], ID: plugin.ShortID(id)}
	}
	return entries
}

func listText(entries []rosterEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "名单（共 %d 人，按参加的先后排序）：", len(entries))
	for _, e := range entries {
		fmt.Fprintf(&b, "\n%d. ", e.Number)
		if e.Nickname != "" {
			b.WriteString(e.Nickname + " ")
		}
		b.WriteString(e.ID)
	}
	return b.String()
}

func listHTML(entries []rosterEntry) string {
	var b strings.Builder
	// 模板是固定的，执行出错只能是模板写错了。
	if err := rosterPage.Execute(&b, entries); err != nil {
		panic(err)
	}
	return b.String()
}

var rosterPage = template.Must(template.New("roster").Parse(`<style>
.roster{padding:26px 32px 28px;background:#fff;color:#1f2937;font-family:Inter,"Noto Sans CJK SC","Noto Color Emoji",sans-serif;font-variant-numeric:tabular-nums}
.roster .title{font-size:20px;line-height:28px;font-weight:600;color:#111827}
.roster .note{margin-top:4px;font-size:13px;line-height:20px;color:#6b7280}
.roster ol{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:2px 24px;margin:16px 0 0;padding:0;list-style:none}
.roster li{display:flex;gap:8px;font-size:14px;line-height:24px;white-space:nowrap}
.roster .number{flex:none;min-width:32px;text-align:right;color:#9ca3af}
.roster .nickname{min-width:0;overflow:hidden;text-overflow:ellipsis;color:#111827}
.roster .id{flex:none;margin-left:auto;font-family:"JetBrains Mono",monospace;color:#6b7280}
</style>
<div class="roster">
<div class="title">名单</div>
<div class="note">共 {{len .}} 人，按参加的先后排序</div>
<ol>{{range .}}<li><span class="number">{{.Number}}</span>{{with .Nickname}}<span class="nickname">{{.}}</span>{{end}}<span class="id">{{.ID}}</span></li>
{{end}}</ol>
</div>
`))
