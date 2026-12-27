package bankofchina

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange"
)

const (
	pageURL = "https://www.boc.cn/sourcedb/whpj/enindex_1619_1.html"
	timeout = 20 * time.Second
	// 页面实际不到 40 KB。
	maxBody    = 1 << 20
	userAgent  = "Mozilla/5.0 (compatible)"
	timeLayout = "2006/01/02 15:04:05"
)

type Client struct {
	http *http.Client
}

func New() *Client {
	return &Client{http: &http.Client{Timeout: timeout}}
}

func (c *Client) Fetch(ctx context.Context) ([]exchange.Rate, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, fmt.Errorf("创建请求：%w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, failure("请求中行的牌价页面", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, &exchange.Unavailable{Reason: fmt.Sprintf("中国银行返回 HTTP %d", resp.StatusCode)}
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, failure("读取中行的牌价页面", err)
	}
	if len(page) > maxBody {
		return nil, pageChanged(fmt.Errorf("页面超过了 %d 字节", maxBody))
	}
	rates, err := parse(page)
	if err != nil {
		return nil, pageChanged(err)
	}
	return rates, nil
}

func pageChanged(err error) error {
	return &exchange.Unavailable{Reason: "中国银行的页面格式已变更", Err: err}
}

func failure(doing string, err error) error {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%s：%w", doing, &exchange.Unavailable{Reason: "连接中国银行超时", Err: err})
	}
	return fmt.Errorf("%s：%w", doing, err)
}

var codePattern = regexp.MustCompile(`^[A-Z]{3}$`)

var header = []string{"Currency Name", "Buying Rate", "Cash Buying Rate", "Selling Rate", "Cash Selling Rate", "Middle Rate", "Pub Time"}

// 表头、任何一行或者货币代码对不上就整页作废，因为那说明页面改了版。
// 列换了顺序时每一格仍然是数，只有核对表头才能发现，否则买入价和卖出价会存反。
func parse(page []byte) ([]exchange.Rate, error) {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return nil, fmt.Errorf("解析中行的牌价页面：%w", err)
	}
	var table *html.Node
	for n := range doc.Descendants() {
		if n.DataAtom == atom.Table && attr(n, "id") == "priceTable" {
			table = n
			break
		}
	}
	if table == nil {
		return nil, errors.New("中行的牌价页面里没有牌价表")
	}
	var rates []exchange.Rate
	headed := false
	type publication struct {
		code string
		at   time.Time
	}
	// 中行有时在表的末尾多列几行上一次发布的牌价，所以同一种货币的发布时间不同时不算重复。
	seen := map[publication]bool{}
	for tr := range table.Descendants() {
		if tr.DataAtom != atom.Tr {
			continue
		}
		heads, cells := cellsOf(tr)
		switch {
		case len(heads) > 0:
			if headed || !slices.Equal(heads, header) {
				return nil, errors.New("中行牌价表的表头变了")
			}
			headed = true
		case len(cells) > 0:
			if !headed {
				return nil, errors.New("中行牌价表没有表头")
			}
			r, err := row(cells)
			if err != nil {
				return nil, fmt.Errorf("中行牌价表的第 %d 行：%w", len(rates)+1, err)
			}
			p := publication{r.Code, r.PublishedAt}
			if seen[p] {
				return nil, fmt.Errorf("中行牌价表里 %s 同一个发布时间的牌价出现了两次", r.Code)
			}
			seen[p] = true
			rates = append(rates, r)
		}
	}
	if len(rates) == 0 {
		return nil, errors.New("中行的牌价表是空的")
	}
	return rates, nil
}

func cellsOf(tr *html.Node) (heads, cells []string) {
	for c := range tr.ChildNodes() {
		switch c.DataAtom {
		case atom.Th:
			heads = append(heads, text(c))
		case atom.Td:
			cells = append(cells, text(c))
		}
	}
	return heads, cells
}

func row(cells []string) (exchange.Rate, error) {
	if len(cells) != 7 {
		return exchange.Rate{}, fmt.Errorf("有 %d 格，应该是 7 格", len(cells))
	}
	if !codePattern.MatchString(cells[0]) {
		return exchange.Rate{}, errors.New("货币代码不是 3 个大写字母")
	}
	var prices [5]*exchange.Decimal
	for i, cell := range cells[1:6] {
		if cell == "" {
			continue
		}
		d, ok := exchange.ParseDecimal(cell)
		if !ok {
			return exchange.Rate{}, fmt.Errorf("第 %d 格不是数", i+2)
		}
		prices[i] = &d
	}
	if prices[4] == nil {
		return exchange.Rate{}, errors.New("没有中行折算价")
	}
	// 中行页面上的发布时间是北京时间，不带时区。
	published, err := time.ParseInLocation(timeLayout, cells[6], timezone.Beijing)
	if err != nil {
		return exchange.Rate{}, errors.New("发布时间的格式不对")
	}
	return exchange.Rate{Code: cells[0], PublishedAt: published, Prices: prices}, nil
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// 发布时间后面跟着不换行空格 U+00A0，strings.TrimSpace 会把它当作空白去掉。
func text(n *html.Node) string {
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return strings.TrimSpace(b.String())
}
