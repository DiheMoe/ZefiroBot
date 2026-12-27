package exchange

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 牌价按写法保存，例如 441.5 是 Units 4415、Scale 1，这样显示出来和中行公布的写法一样，不会变成 441.4999999。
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

// Prices 按 priceLabels 的顺序，是 100 外币折合的人民币。
// 中行没有公布的价是 nil，例如文莱元没有现汇买入价。
// 中行折算价是最后一个，中行总会公布它，读进来的牌价没有它时要当作读错了。
type Rate struct {
	Code        string
	PublishedAt time.Time
	Prices      [5]*Decimal
}

type Point struct {
	PublishedAt time.Time
	Middle      Decimal
}

var priceLabels = [5]string{"现汇买入价", "现钞买入价", "现汇卖出价", "现钞卖出价", "中行折算价"}

// 顺序和 priceLabels 一样。
var priceKeys = [5]string{"spot_buy", "cash_buy", "spot_sell", "cash_sell", "middle"}

const missing = "—"

func published(r Rate) [5]string {
	var out [5]string
	for i, price := range r.Prices {
		out[i] = missing
		if price != nil {
			out[i] = price.String()
		}
	}
	return out
}

func converted(r Rate, amount Decimal) [5]string {
	var out [5]string
	for i, price := range r.Prices {
		out[i] = missing
		if price != nil {
			yuan := new(big.Rat).Mul(price.rat(), amount.rat())
			out[i] = yuanText(yuan.Quo(yuan, big.NewRat(100, 1)))
		}
	}
	return out
}

// 不到 1 元时保留 4 位有效数字，否则小面额货币的几个价都成了 0.04，1 越南盾成了 0.00。
func yuanText(v *big.Rat) string {
	one, ten := big.NewRat(1, 1), big.NewRat(10, 1)
	if v.Cmp(one) >= 0 {
		return v.FloatString(2)
	}
	decimals := 3
	for scaled := new(big.Rat).Set(v); scaled.Sign() > 0 && scaled.Cmp(one) < 0; scaled.Mul(scaled, ten) {
		decimals++
	}
	return strings.TrimSuffix(strings.TrimRight(v.FloatString(decimals), "0"), ".")
}
