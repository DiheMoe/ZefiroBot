package exchange

import "strings"

type currency struct {
	code string
	name string
}

var currencies = []currency{
	{"AED", "阿联酋迪拉姆"},
	{"AUD", "澳大利亚元"},
	{"BND", "文莱元"},
	{"BRL", "巴西雷亚尔"},
	{"CAD", "加拿大元"},
	{"CHF", "瑞士法郎"},
	{"CZK", "捷克克朗"},
	{"DKK", "丹麦克朗"},
	{"EUR", "欧元"},
	{"GBP", "英镑"},
	{"HKD", "港币"},
	{"HUF", "匈牙利福林"},
	{"IDR", "印尼卢比"},
	{"ILS", "以色列谢克尔"},
	{"INR", "印度卢比"},
	{"JPY", "日元"},
	{"KHR", "柬埔寨瑞尔"},
	{"KRW", "韩国元"},
	{"KWD", "科威特第纳尔"},
	{"KZT", "哈萨克斯坦坚戈"},
	{"MNT", "蒙古图格里克"},
	{"MOP", "澳门元"},
	{"MUR", "毛里求斯卢比"},
	{"MXN", "墨西哥比索"},
	{"MYR", "林吉特"},
	{"NOK", "挪威克朗"},
	{"NPR", "尼泊尔卢比"},
	{"NZD", "新西兰元"},
	{"PHP", "菲律宾比索"},
	{"PKR", "巴基斯坦卢比"},
	{"PLN", "波兰兹罗提"},
	{"QAR", "卡塔尔里亚尔"},
	{"RON", "罗马尼亚列伊"},
	{"RSD", "塞尔维亚第纳尔"},
	{"RUB", "卢布"},
	{"SAR", "沙特里亚尔"},
	{"SEK", "瑞典克朗"},
	{"SGD", "新加坡元"},
	{"THB", "泰国铢"},
	{"TRY", "土耳其里拉"},
	{"TWD", "新台币"},
	{"USD", "美元"},
	{"VND", "越南盾"},
	{"ZAR", "南非兰特"},
	{"ZMW", "赞比亚克瓦查"},
}

// 能指好几种货币的叫法不放进来，例如卢比、比索和克朗。
var aliases = map[string]string{
	"美金":    "USD",
	"港元":    "HKD",
	"日币":    "JPY",
	"日圆":    "JPY",
	"韩元":    "KRW",
	"韩币":    "KRW",
	"台币":    "TWD",
	"新币":    "SGD",
	"新加坡币":  "SGD",
	"澳元":    "AUD",
	"加元":    "CAD",
	"加币":    "CAD",
	"纽币":    "NZD",
	"纽元":    "NZD",
	"泰铢":    "THB",
	"泰币":    "THB",
	"马币":    "MYR",
	"澳门币":   "MOP",
	"瑞郎":    "CHF",
	"俄罗斯卢布": "RUB",
	"印尼盾":   "IDR",
}

var currencyByKey = func() map[string]currency {
	byKey := map[string]currency{}
	for _, c := range currencies {
		byKey[c.code] = c
		byKey[c.name] = c
	}
	for alias, code := range aliases {
		byKey[alias] = byKey[code]
	}
	return byKey
}()

// 货币的代码、中文名和 aliases 的键里不能有小写字母，因为 lookup 把 s 整个转成大写再找。
func lookup(s string) (currency, bool) {
	c, ok := currencyByKey[strings.ToUpper(strings.TrimSpace(s))]
	return c, ok
}
