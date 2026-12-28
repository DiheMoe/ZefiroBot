package saucenao

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/imagesearch"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/imagesearch/webimage"
)

const (
	searchURL     = "https://saucenao.com/search.php"
	minSimilarity = 70
	maxLinks      = 3
)

// 页面上别的项目不显示，例如 pixiv ID，链接里已经有了。
var labels = map[string]string{
	"Creator":    "作者",
	"Creator(s)": "作者",
	"Member":     "作者",
	"Author":     "作者",
	"Twitter":    "作者",
	"Material":   "作品",
	"Characters": "角色",
	"Title":      "原名",
	"Est Time":   "位置",
}

type Client struct {
	web *webimage.Client
}

func New() *Client {
	return &Client{web: webimage.New("SauceNAO")}
}

func (c *Client) Search(ctx context.Context, image plugin.Image) (*imagesearch.Match, error) {
	status, page, err := c.web.Upload(ctx, searchURL, "file", image)
	switch {
	case err != nil:
		return nil, err
	case status == http.StatusTooManyRequests:
		return nil, &imagesearch.Unavailable{Reason: "SauceNAO 限制了搜索次数，请稍后再试", Err: errors.New(limitNotice(page))}
	case status != http.StatusOK:
		return nil, &imagesearch.Unavailable{Reason: fmt.Sprintf("SauceNAO 返回 HTTP %d", status)}
	}
	r, err := parse(page)
	if err != nil {
		return nil, &imagesearch.Unavailable{Reason: "SauceNAO 处理不了这张图片，或者页面格式已变更", Err: err}
	}
	if r == nil {
		return nil, nil
	}
	m := &imagesearch.Match{Title: r.title, Details: r.details, Similarity: r.similarity, Links: r.links}
	if r.thumbnail != "" {
		m.Thumbnail = func(ctx context.Context) (plugin.Image, error) { return c.web.Download(ctx, r.thumbnail) }
	}
	return m, nil
}

// 次数用完、搜得太快和失败太多次都是 429，只有页面上的话说得出是哪一种。
func limitNotice(page []byte) string {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return err.Error()
	}
	return truncate.RunesEllipsis(strings.Join(strings.Fields(text(doc)), " "), 200)
}

type result struct {
	title      string
	details    []string
	similarity float64
	links      []string
	thumbnail  string
}

// 结果不是按相似度排的，所以要全部看一遍。
// 没有相似度够高的结果时返回 nil。
func parse(page []byte) (*result, error) {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return nil, fmt.Errorf("解析 SauceNAO 的页面：%w", err)
	}
	if find(doc, func(n *html.Node) bool { return attr(n, "id") == "middle" }) == nil {
		return nil, errors.New("页面里没有显示结果的区域")
	}
	var best *html.Node
	highest := float64(minSimilarity)
	for n := range doc.Descendants() {
		if !hasClass(n, "resulttable") {
			continue
		}
		shown := strings.TrimSuffix(text(find(n, withClass("resultsimilarityinfo"))), "%")
		similarity, err := strconv.ParseFloat(shown, 64)
		if err != nil {
			return nil, fmt.Errorf("读不出结果的相似度：%w", err)
		}
		if similarity >= highest {
			best, highest = n, similarity
		}
	}
	if best == nil {
		return nil, nil
	}
	r := &result{similarity: highest, thumbnail: thumbnail(best)}
	content := find(best, withClass("resultcontent"))
	if content == nil {
		return nil, errors.New("结果里没有内容")
	}
	r.readContent(content)
	r.readLinks(content, find(best, withClass("resultmiscinfo")))
	return r, nil
}

// 粗体字以冒号结尾时是项目名，否则是标题。
func (r *result) readContent(content *html.Node) {
	var label string
	values := map[string][]string{}
	var order []string
	for n := range content.Descendants() {
		if n.Type != html.TextNode || strings.TrimSpace(n.Data) == "" {
			continue
		}
		s := strings.TrimSpace(n.Data)
		if within(n, atom.Strong) {
			name, isLabel := strings.CutSuffix(s, ":")
			if !isLabel {
				r.title = s
				label = ""
				continue
			}
			label = labels[name]
			continue
		}
		// 小字是补充说明，粗体字前面的小字是语言代码。
		if label == "" || n.Parent.DataAtom == atom.Small || hasClass(n.Parent, "subtext") && n.PrevSibling == nil {
			continue
		}
		if values[label] == nil {
			order = append(order, label)
		}
		values[label] = append(values[label], s)
	}
	// 推文没有标题，网站在标题的位置写发布时间。
	if at, err := time.Parse(time.RFC3339, r.title); err == nil {
		r.title = ""
		r.details = append(r.details, "发布时间："+at.Format(time.DateOnly))
	}
	for _, name := range order {
		r.details = append(r.details, name+"："+strings.Join(values[name], "、"))
	}
}

// 内容里的第一个链接是作品，后面的是作者。
func (r *result) readLinks(content, more *html.Node) {
	add := func(n *html.Node) bool {
		link := attr(n, "href")
		if n.DataAtom != atom.A || !strings.HasPrefix(link, "http") || slices.Contains(r.links, link) {
			return false
		}
		r.links = append(r.links, link)
		return true
	}
	find(content, add)
	if more == nil {
		return
	}
	for n := range more.Descendants() {
		if len(r.links) < maxLinks {
			add(n)
		}
	}
}

// 网站把可能是成人内容的图打上马赛克，这样的不要。
func thumbnail(result *html.Node) string {
	img := find(result, func(n *html.Node) bool { return n.DataAtom == atom.Img })
	if img == nil || hasClass(img, "pixelated") || !strings.HasPrefix(attr(img, "src"), "https://") {
		return ""
	}
	return attr(img, "src")
}

func find(root *html.Node, ok func(*html.Node) bool) *html.Node {
	for n := range root.Descendants() {
		if ok(n) {
			return n
		}
	}
	return nil
}

func withClass(name string) func(*html.Node) bool {
	return func(n *html.Node) bool { return hasClass(n, name) }
}

func hasClass(n *html.Node, name string) bool {
	return slices.Contains(strings.Fields(attr(n, "class")), name)
}

func within(n *html.Node, tag atom.Atom) bool {
	for p := range n.Ancestors() {
		if p.DataAtom == tag {
			return true
		}
	}
	return false
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func text(n *html.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return strings.TrimSpace(b.String())
}
