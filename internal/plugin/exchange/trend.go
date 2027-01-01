package exchange

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	defaultDays = 30
	maxDays     = 365
	// 缺的日期太多时只列出这么多个。
	listedDays = 10
	trendUsage = "用法：汇率 走势 货币 [目标货币] [天数]，例如 汇率 走势 美元、汇率 走势 美元 日元 30天，目标货币默认人民币"
)

var daysPattern = regexp.MustCompile(`^([0-9]{1,4})天?$`)

type point struct {
	day   time.Time
	value *big.Rat
}

type trend struct {
	from, to currency
	points   []point
}

func (s *service) trend(ctx context.Context, f []string) (plugin.Reply, error) {
	days := defaultDays
	if n := len(f); n > 0 {
		if m := daysPattern.FindStringSubmatch(f[n-1]); m != nil {
			days, _ = strconv.Atoi(m[1])
			if days < 2 || days > maxDays {
				return plugin.Reply{Text: fmt.Sprintf("天数必须是 2 到 %d 之间的整数", maxDays)}, nil
			}
			f = f[:n-1]
		}
	}
	if len(f) == 0 || len(f) > 2 {
		return plugin.Reply{Text: trendUsage}, nil
	}
	from, ok := lookup(f[0])
	if !ok {
		return plugin.Reply{Text: fmt.Sprintf("认不出货币“%s”，可以发“汇率 搜索 关键词”查找", f[0])}, nil
	}
	to, _ := lookup(defaultList[0])
	if len(f) == 2 {
		if to, ok = lookup(f[1]); !ok {
			return plugin.Reply{Text: fmt.Sprintf("认不出货币“%s”，可以发“汇率 搜索 关键词”查找", f[1])}, nil
		}
	}
	if from == to {
		return plugin.Reply{Text: "两种货币是同一种，换一种目标货币试试"}, nil
	}

	latest, reply, ok := s.latest(ctx)
	if !ok {
		return reply, nil
	}
	since := latest.Date.AddDate(0, 0, -(days - 1))
	stored, err := s.snapshots.Between(ctx, since, latest.Date, []string{from.key(), to.key()})
	if err != nil {
		return plugin.Reply{}, err
	}
	byDay := map[string]Snapshot{latest.day(): latest}
	for _, snapshot := range stored {
		byDay[snapshot.day()] = snapshot
	}
	var missing []time.Time
	for day := since; day.Before(latest.Date); day = day.AddDate(0, 0, 1) {
		if _, ok := byDay[day.Format(time.DateOnly)]; !ok {
			missing = append(missing, day)
		}
	}
	fetched, errs := s.history.fetch(ctx, missing)
	errByDay := map[string]error{}
	var failed []error
	for i, err := range errs {
		switch {
		case err == nil:
			byDay[fetched[i].day()] = fetched[i]
			continue
		case !errors.Is(err, ErrNoSnapshot):
			failed = append(failed, err)
		}
		errByDay[missing[i].Format(time.DateOnly)] = err
	}
	if len(failed) > 0 {
		s.logger.WarnContext(ctx, "有些日子的历史汇率没取到", "days", len(failed), "error", failed[0])
	}

	t := trend{from: from, to: to}
	var noData, unfetched []string
	for day := since; !day.After(latest.Date); day = day.AddDate(0, 0, 1) {
		key := day.Format(time.DateOnly)
		snapshot, ok := byDay[key]
		if !ok {
			if err := errByDay[key]; errors.Is(err, ErrNoSnapshot) || errors.Is(err, errWrongDay) {
				noData = append(noData, key)
			} else {
				unfetched = append(unfetched, key)
			}
			continue
		}
		v, ok := snapshot.rate(from, to)
		if !ok {
			noData = append(noData, key)
			continue
		}
		t.points = append(t.points, point{day: day, value: v})
	}
	notes := gapNotes(noData, unfetched)
	if len(t.points) < 2 {
		return plugin.Reply{Text: strings.Join(append([]string{fmt.Sprintf("最近 %d 天能用的数据不到两天，画不出%s的走势", days, t.pair())}, notes...), "\n")}, nil
	}
	return plugin.Reply{Text: strings.Join(append([]string{t.summary()}, notes...), "\n"), HTML: t.html(notes)}, nil
}

func gapNotes(noData, unfetched []string) []string {
	var notes []string
	if len(noData) > 0 {
		notes = append(notes, fmt.Sprintf("数据源没有这 %d 天的数据：%s", len(noData), listDays(noData)))
	}
	if len(unfetched) > 0 {
		notes = append(notes, fmt.Sprintf("这 %d 天的数据没取到，稍后再查会重新获取：%s", len(unfetched), listDays(unfetched)))
	}
	return notes
}

func listDays(days []string) string {
	if len(days) <= listedDays {
		return strings.Join(days, "、")
	}
	return strings.Join(days[:listedDays], "、") + " 等"
}

func (t trend) pair() string {
	return fmt.Sprintf("%s兑%s（%s/%s）", t.from.name, t.to.name, t.from.code, t.to.code)
}

type marks struct {
	first, latest, high, low point
}

func (t trend) marks() marks {
	m := marks{first: t.points[0], latest: t.points[len(t.points)-1], high: t.points[0], low: t.points[0]}
	for _, p := range t.points {
		if p.value.Cmp(m.high.value) > 0 {
			m.high = p
		}
		if p.value.Cmp(m.low.value) < 0 {
			m.low = p
		}
	}
	return m
}

func (m marks) change() string {
	r := new(big.Rat).Sub(m.latest.value, m.first.value)
	r.Quo(r, m.first.value).Mul(r, big.NewRat(100, 1))
	text := r.FloatString(2) + "%"
	if r.Sign() > 0 {
		return "+" + text
	}
	return text
}

func (m marks) span() string {
	return m.first.day.Format(time.DateOnly) + " 至 " + m.latest.day.Format(time.DateOnly)
}

func (t trend) unit() string {
	return fmt.Sprintf("1 %s折合的%s", t.from.name, t.to.name)
}

func (t trend) summary() string {
	m := t.marks()
	return fmt.Sprintf("%s，%s，%s，单位是 %s：最新 %s（%s），最高 %s（%s），最低 %s（%s），区间涨跌 %s",
		t.pair(), dateNote, m.span(), t.unit(),
		rateText(m.latest.value), m.latest.day.Format(time.DateOnly),
		rateText(m.high.value), m.high.day.Format(time.DateOnly),
		rateText(m.low.value), m.low.day.Format(time.DateOnly), m.change())
}
