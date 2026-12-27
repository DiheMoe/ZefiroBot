package exchange

import (
	"fmt"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
)

type trend struct {
	currency currency
	days     int
	points   []Point
	oneDay   bool
}

// points 不能为空。
func newTrend(c currency, days int, points []Point) trend {
	t := trend{currency: c, days: days, oneDay: day(points[0]) == day(points[len(points)-1])}
	if t.oneDay {
		t.points = points
		return t
	}
	for i, p := range points {
		if i+1 == len(points) || day(points[i+1]) != day(p) {
			t.points = append(t.points, p)
		}
	}
	return t
}

func day(p Point) string { return p.PublishedAt.In(timezone.Beijing).Format(time.DateOnly) }

func (t trend) date(p Point) string {
	if t.oneDay {
		return p.PublishedAt.In(timezone.Beijing).Format(publishLayout)
	}
	return day(p)
}

func (t trend) title() string {
	return fmt.Sprintf("%s（%s）中行折算价，最近 %d 天", t.currency.name, t.currency.code, t.days)
}

func (t trend) summary() string {
	return t.title() + "：" + t.extremes()
}

type mark struct {
	name  string
	point Point
}

func (t trend) marks() [3]mark {
	latest, high, low := t.points[len(t.points)-1], t.points[0], t.points[0]
	for _, p := range t.points {
		if p.Middle.rat().Cmp(high.Middle.rat()) > 0 {
			high = p
		}
		if p.Middle.rat().Cmp(low.Middle.rat()) < 0 {
			low = p
		}
	}
	return [3]mark{{"最新", latest}, {"最高", high}, {"最低", low}}
}

func (t trend) extremes() string {
	parts := make([]string, 0, 3)
	for _, m := range t.marks() {
		parts = append(parts, fmt.Sprintf("%s %s（%s）", m.name, m.point.Middle, t.date(m.point)))
	}
	note := ""
	if !t.oneDay {
		note = "，按每天最后一次公布的价算"
	}
	return strings.Join(parts, "，") + note + fmt.Sprintf("。单位是 100 %s折合的人民币元", t.currency.name)
}
