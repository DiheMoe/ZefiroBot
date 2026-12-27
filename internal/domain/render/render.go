package render

import (
	"regexp"
	"slices"
	"strings"
)

type Format string

const (
	PNG  Format = "png"
	JPEG Format = "jpeg"
)

type Picture struct {
	Data   []byte
	Format Format
}

type Theme struct {
	Template string
	Palette  string
}

// General 为 false 的模板是给账单、早报这类专门的内容用的，不能用来渲染普通的回复。
type Template struct {
	Name    string
	Palette string
	General bool
	Default bool
}

type Palette struct {
	Name string
}

type QRCode struct {
	URL   string
	Label string
}

// Body 是 Markdown，Images 是正文里引用的图片，其余几项是模板的槽位。
type Document struct {
	Title    string
	Badge    string
	Subtitle string
	Footer   string
	QRCode   QRCode
	Body     string
	Images   map[string][]byte
}

type Code struct {
	Source   string
	Language string
	Filename string
	Theme    string
	Backdrop string
}

// ImageScheme 加上一张图片的名字，就是 Markdown 和 HTML 里引用它的地址。
const ImageScheme = "asset://"

var imageAddress = regexp.MustCompile(ImageScheme + `(\w+)`)

func ImageNames(content string) []string {
	var names []string
	for _, m := range imageAddress.FindAllStringSubmatch(content, -1) {
		if !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	return names
}

var diagrams = map[string]bool{"mermaid": true, "echarts": true, "chart": true, "svg": true}

func IsDiagram(language string) bool {
	return diagrams[strings.ToLower(language)]
}
