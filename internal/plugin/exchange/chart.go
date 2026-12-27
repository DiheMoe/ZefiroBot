package exchange

import (
	"cmp"
	"fmt"
	"html/template"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// 图的左右各留 56 个像素，和 .chart 的 padding 一样。
	svgWidth   = plugin.HTMLWidth - 2*56.0
	svgHeight  = 344.0
	plotTop    = 6.0
	plotBottom = 306.0
	// 画图时页面的脚本不运行，量不了字宽，所以按 15px 的 Inter 估算，给纵轴的刻度留出位置。
	digitWidth = 9.0
	yMargin    = 0.08
	maxXTicks  = 5
)

type valueAxis struct {
	min, max float64
	ticks    []float64
	decimals int
}

// 范围不扩到最近的刻度上，否则刻度的间隔大时折线只占图里的一小段高度。
func newValueAxis(lo, hi float64) valueAxis {
	pad := cmp.Or((hi-lo)*yMargin, math.Abs(lo)/100, 1)
	a := valueAxis{min: lo - pad, max: hi + pad}
	top := int(math.Floor(math.Log10(a.max - a.min)))
	for e := top - 1; e <= top; e++ {
		for _, m := range []float64{1, 2, 5} {
			step := m * math.Pow10(e)
			first, last := math.Ceil(a.min/step), math.Floor(a.max/step)
			if a.ticks != nil && !nearerFour(int(last-first)+1, len(a.ticks)) {
				continue
			}
			a.ticks, a.decimals = []float64{}, max(0, -e)
			for k := first; k <= last; k++ {
				a.ticks = append(a.ticks, k*step)
			}
		}
	}
	return a
}

func nearerFour(n, than int) bool {
	d, dThan := abs(n-4), abs(than-4)
	return d < dThan || d == dThan && n > than
}

func abs(n int) int { return max(n, -n) }

func (a valueAxis) label(v float64) string {
	return strconv.FormatFloat(v, 'f', a.decimals, 64)
}

type xTick struct {
	at    float64
	label string
}

// 好几天的数据按日期放，不按发布的时刻，点才和日期的刻度对齐。
func (t trend) position(p Point) float64 {
	at := p.PublishedAt.In(timezone.Beijing)
	if t.oneDay {
		return float64(at.Hour()*60+at.Minute()) + float64(at.Second())/60
	}
	return float64(dayNumber(at))
}

func dayNumber(at time.Time) int64 {
	y, m, d := at.In(timezone.Beijing).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

func dayOf(n int64) time.Time { return time.Unix(n*86400, 0).UTC() }

func (t trend) xTicks() []xTick {
	first, last := t.points[0], t.points[len(t.points)-1]
	from, to := dayNumber(first.PublishedAt), dayNumber(last.PublishedAt)
	switch {
	case t.oneDay:
		return clockTicks(t.position(first), t.position(last))
	case to-from <= 60:
		return dayTicks(from, to)
	}
	return monthTicks(from, to)
}

func xStep(steps []int, count func(step int) int) int {
	for _, s := range steps {
		if count(s) <= maxXTicks {
			return s
		}
	}
	return steps[len(steps)-1]
}

func clockTicks(from, to float64) []xTick {
	clock := func(minute float64) xTick {
		m := int(minute)
		return xTick{minute, fmt.Sprintf("%02d:%02d", m/60, m%60)}
	}
	first := func(step int) int { return int(math.Ceil(from / float64(step))) }
	last := func(step int) int { return int(math.Floor(to / float64(step))) }
	step := xStep([]int{5, 10, 15, 30, 60, 120, 180, 240, 360}, func(s int) int { return last(s) - first(s) + 1 })
	var ticks []xTick
	for k := first(step); k <= last(step); k++ {
		ticks = append(ticks, clock(float64(k*step)))
	}
	if len(ticks) >= 2 {
		return ticks
	}
	ticks = []xTick{clock(from)}
	if to > from {
		ticks = append(ticks, clock(to))
	}
	return ticks
}

// 从最后一天往前数，这样最新的日期总在刻度上。
func dayTicks(from, to int64) []xTick {
	step := xStep([]int{1, 2, 3, 5, 7, 10, 14}, func(s int) int { return int(to-from)/s + 1 })
	var ticks []xTick
	for n := to; n >= from; n -= int64(step) {
		ticks = append(ticks, xTick{float64(n), dayOf(n).Format("01-02")})
	}
	return ticks
}

func monthTicks(from, to int64) []xTick {
	start := dayOf(from)
	var months []time.Time
	for m := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC); m.Unix()/86400 <= to; m = m.AddDate(0, 1, 0) {
		if m.Unix()/86400 >= from {
			months = append(months, m)
		}
	}
	shown := func(m time.Time, step int) bool { return (int(m.Month())-1)%step == 0 }
	step := xStep([]int{1, 2, 3, 6, 12}, func(s int) int {
		n := 0
		for _, m := range months {
			if shown(m, s) {
				n++
			}
		}
		return n
	})
	var ticks []xTick
	for _, m := range months {
		if shown(m, step) {
			ticks = append(ticks, xTick{float64(m.Unix() / 86400), m.Format("2006-01")})
		}
	}
	return ticks
}

type chartView struct {
	Name, Latest   string
	Width, Height  float64
	Left, Right    string
	Top, Bottom    string
	TickX, XLabelY string
	XTickEnd       string
	YTicks, XTicks []chartTick
	Line, Area     string
	Last           chartPoint
}

type chartTick struct{ At, Label string }

type chartPoint struct{ X, Y string }

func px(v float64) string {
	return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
}

func (t trend) view() chartView {
	values := make([]float64, len(t.points))
	for i, p := range t.points {
		values[i], _ = p.Middle.rat().Float64()
	}
	y := newValueAxis(slices.Min(values), slices.Max(values))

	widest := 0
	for _, v := range y.ticks {
		widest = max(widest, len(y.label(v)))
	}
	left, right := float64(widest)*digitWidth+14, svgWidth
	yOf := func(v float64) float64 { return plotBottom - (v-y.min)/(y.max-y.min)*(plotBottom-plotTop) }
	x0, x1 := t.position(t.points[0]), t.position(t.points[len(t.points)-1])
	xOf := func(x float64) float64 {
		if x0 == x1 {
			return (left + right) / 2
		}
		return left + (x-x0)/(x1-x0)*(right-left)
	}

	v := chartView{
		Name:     fmt.Sprintf("100 %s的中行折算价", t.currency.name),
		Latest:   t.points[len(t.points)-1].Middle.String(),
		Width:    svgWidth,
		Height:   svgHeight,
		Left:     px(left),
		Right:    px(right),
		Top:      px(plotTop),
		Bottom:   px(plotBottom),
		TickX:    px(left - 14),
		XLabelY:  px(plotBottom + 30),
		XTickEnd: px(plotBottom + 6),
	}
	for _, tick := range y.ticks {
		v.YTicks = append(v.YTicks, chartTick{px(yOf(tick)), y.label(tick)})
	}
	for _, tick := range t.xTicks() {
		v.XTicks = append(v.XTicks, chartTick{px(xOf(tick.at)), tick.label})
	}
	line := make([]string, len(t.points))
	for i, p := range t.points {
		v.Last = chartPoint{px(xOf(t.position(p))), px(yOf(values[i]))}
		line[i] = v.Last.X + "," + v.Last.Y
	}
	v.Line = "M" + strings.Join(line, "L")
	v.Area = fmt.Sprintf("%sL%s,%sL%s,%sZ", v.Line, px(xOf(x1)), v.Bottom, px(xOf(x0)), v.Bottom)
	return v
}

func (t trend) html() string {
	var b strings.Builder
	// 模板是固定的，执行出错只能是模板写错了。
	if err := chartPage.Execute(&b, t.view()); err != nil {
		panic(err)
	}
	return b.String()
}

var chartPage = template.Must(template.New("chart").Parse(`<style>
.chart{padding:48px 56px 40px;background:#fff;color:#111827;font-family:Inter,"Noto Sans CJK SC",sans-serif}
.chart .name{font-size:18px;line-height:26px;color:#6b7280}
.chart .latest{margin-top:4px;font-size:52px;line-height:60px;font-weight:600;letter-spacing:-.02em}
.chart .latest span{margin-left:8px;font-size:20px;font-weight:400;letter-spacing:0;color:#6b7280}
.chart svg{display:block;margin-top:32px;overflow:visible}
.chart text{font-size:15px;fill:#6b7280}
.chart .grid{stroke:#eceef1}
.chart .axis{stroke:#9ca3af}
.chart .line{fill:none;stroke:#2f80ed;stroke-width:2.5;stroke-linejoin:round;stroke-linecap:round}
.chart .dot{fill:#2f80ed}
</style>
<div class="chart">
<div class="name">{{.Name}}</div>
<div class="latest">{{.Latest}}<span>元</span></div>
<svg width="{{.Width}}" height="{{.Height}}" viewBox="0 0 {{.Width}} {{.Height}}">
<defs><linearGradient id="area" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#2f80ed" stop-opacity=".12"/><stop offset="1" stop-color="#2f80ed" stop-opacity="0"/></linearGradient></defs>
{{range .YTicks}}<line class="grid" x1="{{$.Left}}" x2="{{$.Right}}" y1="{{.At}}" y2="{{.At}}"/>
<text x="{{$.TickX}}" y="{{.At}}" text-anchor="end" dominant-baseline="central">{{.Label}}</text>
{{end}}<path fill="url(#area)" d="{{.Area}}"/>
<line class="axis" x1="{{.Left}}" x2="{{.Left}}" y1="{{.Top}}" y2="{{.Bottom}}"/>
<line class="axis" x1="{{.Left}}" x2="{{.Right}}" y1="{{.Bottom}}" y2="{{.Bottom}}"/>
{{range .XTicks}}<line class="axis" x1="{{.At}}" x2="{{.At}}" y1="{{$.Bottom}}" y2="{{$.XTickEnd}}"/>
<text x="{{.At}}" y="{{$.XLabelY}}" text-anchor="middle">{{.Label}}</text>
{{end}}<path class="line" d="{{.Line}}"/>
<circle class="dot" cx="{{.Last.X}}" cy="{{.Last.Y}}" r="5"/>
</svg>
</div>
`))
