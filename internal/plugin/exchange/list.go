package exchange

import (
	"fmt"
	"html/template"
	"slices"
	"strings"
)

func listText() string {
	return fmt.Sprintf("支持 %d 种货币和资产，列表见图片，也可以发“汇率 搜索 关键词”查找", len(currencies))
}

// 完全相同的排在最前面，然后是开头相同的。q 要先经过 normalize。
func matching(q string) []currency {
	type match struct {
		c    currency
		rank int
	}
	var found []match
	for _, c := range currencies {
		rank := -1
		for _, key := range append([]string{c.code, c.name}, aliasesByCode[c.code]...) {
			key = normalize(key)
			switch {
			case key == q:
				rank = 0
			case strings.HasPrefix(key, q) && rank != 0:
				rank = 1
			case strings.Contains(key, q) && rank < 0:
				rank = 2
			}
		}
		if rank >= 0 {
			found = append(found, match{c, rank})
		}
	}
	slices.SortStableFunc(found, func(a, b match) int { return a.rank - b.rank })
	sorted := make([]currency, len(found))
	for i, m := range found {
		sorted[i] = m.c
	}
	return sorted
}

func search(query string) string {
	q := normalize(query)
	if q == "" {
		return "用法：汇率 搜索 关键词，关键词可以是中文名、代码或别名的一部分，例如 汇率 搜索 法郎"
	}
	found := matching(q)
	if len(found) == 0 {
		return fmt.Sprintf("没有找到和“%s”相关的货币，可以发“汇率 列表”看全部", query)
	}
	lines := []string{fmt.Sprintf("找到 %d 个和“%s”相关的货币：", len(found), query)}
	for _, c := range found[:min(len(found), searchLimit)] {
		line := c.name + " " + c.code
		if a := aliasesByCode[c.code]; len(a) > 0 {
			line += "，别名：" + strings.Join(a, "、")
		}
		lines = append(lines, line)
	}
	if len(found) > searchLimit {
		lines = append(lines, fmt.Sprintf("只列出前 %d 个，换个更具体的关键词试试", searchLimit))
	}
	return strings.Join(lines, "\n")
}

type listSection struct {
	Name  string
	Items []listItem
}

type listItem struct{ Name, Code string }

// ListPage 是“汇率 列表”那张图的页面，listimage 用它重新生成 list.png。
func ListPage() string {
	sections := make([]listSection, len(categoryNames))
	for i, name := range categoryNames {
		sections[i].Name = name
	}
	for _, c := range currencies {
		sections[c.category].Items = append(sections[c.category].Items, listItem{c.name, c.code})
	}
	var b strings.Builder
	// 模板是固定的，执行出错只能是模板写错了。
	if err := listPage.Execute(&b, struct {
		Count    int
		Sections []listSection
	}{len(currencies), sections}); err != nil {
		panic(err)
	}
	return b.String()
}

var listPage = template.Must(template.New("list").Parse(`<!doctype html>
<meta charset="utf-8">
<style>
body{margin:0}
.list{width:720px;padding:40px 40px 32px;box-sizing:border-box;background:#fff;color:#111827;font-family:Inter,"Noto Sans CJK SC",sans-serif}
.list h1{margin:0;font-size:30px;line-height:40px;font-weight:600}
.list .note{margin-top:6px;font-size:15px;line-height:22px;color:#6b7280}
.list h2{margin:28px 0 8px;padding-bottom:6px;border-bottom:2px solid #2f80ed;font-size:19px;line-height:28px;font-weight:600;color:#2f80ed}
.list h2 span{margin-left:8px;font-size:14px;font-weight:400;color:#6b7280}
.list ul{display:grid;grid-template-columns:repeat(3,1fr);column-gap:16px;margin:0;padding:0;list-style:none}
.list li{display:flex;justify-content:space-between;gap:6px;padding:5px 0;border-bottom:1px solid #eceef1;font-size:15px;line-height:21px}
.list li b{font-weight:400}
.list li code{flex:none;font-family:inherit;color:#6b7280}
</style>
<div class="list">
<h1>汇率支持的货币和资产</h1>
<div class="note">共 {{.Count}} 种。查询时可以写中文名、代码或常用别名，代码不分大小写；发“汇率 搜索 关键词”可以查别名</div>
{{range .Sections}}<h2>{{.Name}}<span>{{len .Items}} 种</span></h2>
<ul>{{range .Items}}<li><b>{{.Name}}</b><code>{{.Code}}</code></li>{{end}}</ul>
{{end}}</div>
`))
