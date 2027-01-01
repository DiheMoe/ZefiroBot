package exchange

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 12.50 存成 Units 1250、Scale 2，回复里的金额才和用户写的一样。
type Decimal struct {
	Units int64
	Scale int32
}

// 整数和小数合起来最多 18 位，Units 放得下。
var decimalPattern = regexp.MustCompile(`^([0-9]{1,12})(?:\.([0-9]{1,6}))?$`)

func ParseDecimal(s string) (Decimal, bool) {
	m := decimalPattern.FindStringSubmatch(s)
	if m == nil {
		return Decimal{}, false
	}
	units, _ := strconv.ParseInt(m[1]+m[2], 10, 64)
	return Decimal{Units: units, Scale: int32(len(m[2]))}, true
}

func (d Decimal) String() string {
	s := strconv.FormatInt(d.Units, 10)
	scale := int(d.Scale)
	if scale == 0 {
		return s
	}
	if len(s) <= scale {
		s = strings.Repeat("0", scale-len(s)+1) + s
	}
	return s[:len(s)-scale] + "." + s[len(s)-scale:]
}

func (d Decimal) rat() *big.Rat {
	denom := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(d.Scale)), nil)
	return new(big.Rat).SetFrac(big.NewInt(d.Units), denom)
}

// Rates 的键是小写的代码，值是 1 美元折合的数量。
type Snapshot struct {
	Date  time.Time
	Rates map[string]json.Number
}

func NewSnapshot(date string, rates map[string]json.Number) (Snapshot, error) {
	day, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return Snapshot{}, fmt.Errorf("日期 %q 不是 YYYY-MM-DD 格式", date)
	}
	for code, v := range rates {
		if _, ok := parseRate(v); !ok {
			return Snapshot{}, fmt.Errorf("%s 的 %s 汇率 %q 不是正数", date, code, v)
		}
	}
	return Snapshot{Date: day, Rates: rates}, nil
}

// 指数限制在两位以内，否则 1e999999999 这样的数在 SetString 里要占掉大量内存。
var ratePattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?(?:[eE][-+]?[0-9]{1,2})?$`)

func parseRate(v json.Number) (*big.Rat, bool) {
	if !ratePattern.MatchString(string(v)) {
		return nil, false
	}
	r, _ := new(big.Rat).SetString(string(v))
	return r, r.Sign() > 0
}

func (s Snapshot) day() string { return s.Date.Format(time.DateOnly) }

// 1 from 折合多少 to。
func (s Snapshot) rate(from, to currency) (r *big.Rat, ok bool) {
	f, okFrom := s.Rates[from.key()]
	t, okTo := s.Rates[to.key()]
	if !okFrom || !okTo {
		return nil, false
	}
	fr, _ := parseRate(f)
	tr, _ := parseRate(t)
	return tr.Quo(tr, fr), true
}

func (s Snapshot) convert(amount Decimal, from, to currency) (*big.Rat, bool) {
	r, ok := s.rate(from, to)
	if !ok {
		return nil, false
	}
	return r.Mul(r, amount.rat()), true
}

var hundredth = big.NewRat(1, 100)

// 不到 0.01 时保留两位有效数字，否则小面额的结果都成了 0.00。
func amountText(v *big.Rat) string {
	abs := new(big.Rat).Abs(v)
	if abs.Sign() == 0 || abs.Cmp(hundredth) >= 0 {
		return v.FloatString(2)
	}
	decimals := 2
	ten := big.NewRat(10, 1)
	for scaled := new(big.Rat).Mul(abs, big.NewRat(100, 1)); scaled.Cmp(ten) < 0; scaled.Mul(scaled, ten) {
		decimals++
	}
	return v.FloatString(decimals)
}

// 至少 4 位有效数字，否则日元兑人民币这样的走势看不出涨跌。
func rateText(v *big.Rat) string {
	f, _ := v.Float64()
	return v.FloatString(max(2, 3-int(math.Floor(math.Log10(f)))))
}
