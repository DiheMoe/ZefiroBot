package markdown

import (
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

type Kind int

const (
	Other Kind = iota
	Code
	Table
)

// End 等于下一个同级块的 Start，所以块后面的空行也算在块里。
type Block struct {
	Kind     Kind
	Start    int
	End      int
	Language string
	Children []Block
	fence    string
}

var parser = goldmark.New(goldmark.WithExtensions(extension.Table)).Parser()

func Blocks(source string) []Block {
	src := []byte(source)
	return blocksOf(parser.Parse(text.NewReader(src)), source, src, 0, len(src))
}

func blocksOf(parent ast.Node, source string, src []byte, start, end int) []Block {
	var blocks []Block
	var nodes []ast.Node
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		pos := n.Pos()
		// 表格紧跟在段落后面时，goldmark 记下的是段落的位置。
		if t, ok := n.(*extast.Table); ok {
			pos = t.FirstChild().Pos()
		}
		// goldmark 对没有内容行的块返回 -1，这样的块算进前一个块里。
		if pos < 0 {
			continue
		}
		// 外层块的缩进里有制表符时，goldmark 把制表符剩下的列也算成字节，位置最多偏后 3 个字节，可能落到下一行或者越过末尾。
		// 围栏至少 3 个字符，所以围栏代码块的位置仍在开头一行上，别的块限制在外层块里，并且不早于前一个同级块。
		pos = min(pos, end)
		b := Block{Start: max(strings.LastIndexByte(source[:pos], '\n')+1, start)}
		start = b.Start
		switch n := n.(type) {
		case *ast.FencedCodeBlock:
			b.Kind = Code
			b.Language = string(n.Language(src))
			b.fence = closing(firstLine(source[b.Start:]))
		case *ast.CodeBlock:
			b.Kind = Code
		case *extast.Table:
			b.Kind = Table
		}
		blocks = append(blocks, b)
		nodes = append(nodes, n)
	}
	for i := range blocks {
		blocks[i].End = end
		if i+1 < len(blocks) {
			blocks[i].End = blocks[i+1].Start
		}
		switch nodes[i].Kind() {
		case ast.KindBlockquote, ast.KindList, ast.KindListItem:
			blocks[i].Children = blocksOf(nodes[i], source, src, blocks[i].Start, blocks[i].End)
		}
	}
	return blocks
}

// 列表标记换成空格，引用块的 > 留着，否则补上的收尾落在列表项或引用块外面，关不上代码块。
func closing(opening string) string {
	i := strings.IndexAny(opening, "`~")
	rest := opening[i:]
	fence := rest[:len(rest)-len(strings.TrimLeft(rest, rest[:1]))]
	prefix := strings.Map(func(r rune) rune {
		if r == '>' || r == '\t' {
			return r
		}
		return ' '
	}, opening[:i])
	return prefix + fence
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

const blank = " \t\r\n"

// 切进围栏代码块时，code 是这个代码块，head 的末尾补上收尾，rest 的开头补上代码块的开头一行。
// 切进表格时，rest 的开头补上表格的标题行和分隔行，否则 rest 里剩下的行显示出来不是表格。
func Cut(source string, room int) (head, rest string, code *Block) {
	limit := byteOffset(source, room)
	if limit == len(source) {
		return source, "", nil
	}
	c := cutter{source: source, room: room, limit: limit, half: byteOffset(source, room/2)}
	at, b, inside := c.cut(Blocks(source))
	head = strings.TrimRight(source[:at], blank)
	rest = strings.TrimLeft(source[at:], "\r\n")
	if inside && b.Kind == Table {
		rest = tableHead(source[b.Start:]) + "\n" + rest
	}
	switch {
	case inside && b.fence != "":
		head += "\n" + b.fence
		rest = firstLine(source[b.Start:]) + "\n" + rest
		code = b
	// rest 从列表里的一行开始时，原来的缩进单独发出去会变成缩进代码块，所以除了代码块都去掉开头的空白。
	case b == nil || b.Kind != Code:
		rest = strings.TrimLeft(rest, " \t")
	}
	return head, rest, code
}

type cutter struct {
	source string
	room   int
	limit  int
	half   int
}

// 一个块整个放得进 room 时不从中间切开，切开的代码块、表格和列表都不好读。
func (c cutter) cut(blocks []Block) (at int, b *Block, inside bool) {
	for i := range blocks {
		b := &blocks[i]
		if c.fits(b.End) {
			continue
		}
		before := c.fits(b.Start) && strings.TrimSpace(c.source[:b.Start]) != ""
		whole := utf8.RuneCountInString(strings.TrimRight(c.source[b.Start:b.End], blank)) <= c.room
		if before && (whole || b.Start >= c.limit) {
			return b.Start, b, false
		}
		if len(b.Children) > 0 {
			return c.cut(b.Children)
		}
		at, inside := c.within(b, before)
		return at, b, inside
	}
	return c.limit, nil, false
}

func (c cutter) fits(at int) bool {
	return len(strings.TrimRight(c.source[:at], blank)) <= c.limit
}

// 依次找后半段里的换行、后半段里块的开头、句末，最后才从任意位置切，否则切下来的一段可能很短，或者从一行的中间切开。
func (c cutter) within(b *Block, before bool) (at int, inside bool) {
	low, limit := b.Start, c.limit
	switch {
	case b.fence != "":
		low = min(low+len(firstLine(c.source[b.Start:]))+1, b.End)
		limit = back(c.source, limit, len("\n"+b.fence))
	// 只在标题行和分隔行之后切，否则 rest 补上这两行以后可能不比 source 短，接着切下去只会发出一条条只有表头的消息。
	case b.Kind == Table:
		low = min(low+len(tableHead(c.source[b.Start:]))+1, b.End)
	}
	limit = max(limit, low)
	if i := strings.LastIndexByte(c.source[low:limit], '\n'); i >= 0 && low+i+1 > c.half {
		return low + i + 1, true
	}
	if before && b.Start > c.half {
		return b.Start, false
	}
	if b.Kind != Code {
		for p := limit; p > low; {
			if sentenceEnd(c.source, p) {
				return p, true
			}
			_, size := utf8.DecodeLastRuneInString(c.source[:p])
			p -= size
		}
	}
	switch {
	case limit > low:
		return limit, true
	case before:
		return b.Start, false
	}
	return c.limit, false
}

func tableHead(table string) string {
	title, rest, _ := strings.Cut(table, "\n")
	return title + "\n" + firstLine(rest)
}

func sentenceEnd(s string, p int) bool {
	r, _ := utf8.DecodeLastRuneInString(s[:p])
	switch r {
	case '。', '！', '？':
		return true
	case '.', '!', '?':
		return p == len(s) || s[p] == ' ' || s[p] == '\n'
	}
	return false
}

func byteOffset(s string, runes int) int {
	for i := range s {
		if runes == 0 {
			return i
		}
		runes--
	}
	return len(s)
}

func back(s string, p, runes int) int {
	for ; runes > 0 && p > 0; runes-- {
		_, size := utf8.DecodeLastRuneInString(s[:p])
		p -= size
	}
	return p
}

// 围栏比 text 里最长的一串反引号还长，text 里的反引号就不会提前结束代码块。
func CodeBlock(text string) string {
	fence := strings.Repeat("`", max(3, longestBackticks(text)+1))
	return fence + "\n" + text + "\n" + fence
}

// text 以反引号开头或结尾时两边各加一个空格，否则它会和外面的反引号连成一串，CommonMark 显示时会去掉这一对空格。
func CodeSpan(text string) string {
	fence := strings.Repeat("`", longestBackticks(text)+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		text = " " + text + " "
	}
	return fence + text + fence
}

func longestBackticks(text string) int {
	longest, run := 0, 0
	for _, r := range text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return longest
}
