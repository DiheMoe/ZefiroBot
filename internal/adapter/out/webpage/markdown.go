package webpage

import (
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/DiheMoe/ZefiroBot/internal/lib/markdown"
)

type converter struct {
	out  strings.Builder
	base *url.URL
	gap  int
}

func toMarkdown(n *html.Node, base *url.URL) string {
	m := converter{base: base}
	m.walk(n)
	return strings.TrimSpace(m.out.String())
}

func (m *converter) inner(n *html.Node) string {
	sub := converter{base: m.base}
	sub.children(n)
	return strings.TrimSpace(sub.out.String())
}

func (m *converter) lineBreaks(n int) {
	if m.out.Len() > 0 {
		m.gap = max(m.gap, n)
	}
}

func (m *converter) write(s string) {
	m.out.WriteString(strings.Repeat("\n", m.gap))
	m.gap = 0
	m.out.WriteString(s)
}

func (m *converter) children(n *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		m.walk(c)
	}
}

func (m *converter) block(n *html.Node, breaks int, prefix string) {
	m.lineBreaks(breaks)
	if prefix != "" {
		m.write(prefix)
	}
	m.children(n)
	m.lineBreaks(breaks)
}

func (m *converter) ordered(ol *html.Node) {
	m.lineBreaks(1)
	index := 0
	for c := ol.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom != atom.Li {
			m.walk(c)
			continue
		}
		index++
		m.block(c, 1, strconv.Itoa(index)+". ")
	}
	m.lineBreaks(1)
}

func (m *converter) walk(n *html.Node) {
	if n.Type == html.TextNode {
		m.text(n.Data)
		return
	}
	if n.Type != html.ElementNode {
		m.children(n)
		return
	}
	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Noscript, atom.Iframe, atom.Svg, atom.Template, atom.Head, atom.Img, atom.Button:
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		m.block(n, 2, strings.Repeat("#", int(n.Data[1]-'0'))+" ")
	case atom.P, atom.Div, atom.Section, atom.Article, atom.Main, atom.Figure, atom.Figcaption, atom.Table, atom.Dl, atom.Hr:
		m.block(n, 2, "")
	case atom.Ul:
		m.block(n, 1, "")
	case atom.Ol:
		m.ordered(n)
	case atom.Li:
		m.block(n, 1, "- ")
	case atom.Tr, atom.Dt, atom.Dd:
		m.block(n, 1, "")
	case atom.Td, atom.Th:
		if n.PrevSibling != nil {
			m.write(" | ")
		}
		m.children(n)
	case atom.Br:
		m.lineBreaks(1)
	case atom.Blockquote:
		m.lineBreaks(2)
		m.write("> " + strings.ReplaceAll(m.inner(n), "\n", "\n> "))
		m.lineBreaks(2)
	case atom.Pre:
		m.lineBreaks(2)
		m.write(markdown.CodeBlock(strings.Trim(plainText(n), "\n")))
		m.lineBreaks(2)
	case atom.Code:
		m.write(markdown.CodeSpan(strings.TrimSpace(plainText(n))))
	case atom.A:
		m.link(n)
	default:
		m.children(n)
	}
}

func (m *converter) text(s string) {
	words := strings.Fields(s)
	if len(words) == 0 {
		if m.gap == 0 && m.out.Len() > 0 && !strings.HasSuffix(m.out.String(), " ") {
			m.out.WriteString(" ")
		}
		return
	}
	text := strings.Join(words, " ")
	if m.gap == 0 && m.out.Len() > 0 && (s[0] == ' ' || s[0] == '\n' || s[0] == '\t') && !strings.HasSuffix(m.out.String(), " ") {
		text = " " + text
	}
	if last := s[len(s)-1]; last == ' ' || last == '\n' || last == '\t' {
		text += " "
	}
	m.write(text)
}

func (m *converter) link(n *html.Node) {
	text := m.inner(n)
	if text == "" {
		return
	}
	target, err := m.base.Parse(strings.TrimSpace(attr(n, "href")))
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || samePage(target, m.base) {
		m.write(text)
		return
	}
	m.write("[" + text + "](" + target.String() + ")")
}

func samePage(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && a.Host == b.Host && a.Path == b.Path && a.RawQuery == b.RawQuery
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func plainText(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(plainText(c))
	}
	return b.String()
}
