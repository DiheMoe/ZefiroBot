package webpage

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"

	readability "codeberg.org/readeck/go-readability/v2"
	"golang.org/x/net/html"

	"github.com/DiheMoe/ZefiroBot/internal/lib/selfexec"
)

const ExtractHTMLCommand = "extract-html"

const extractMemory = 256 << 20

type extractedHTML struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// 返回的错误里不能有链接和网页的内容，因为它会写到标准错误，父进程把它记进 Warn 日志。
func RunExtractHTML(args []string) error {
	return runExtractHTML(args, extractMemory)
}

func runExtractHTML(args []string, memory uint64) error {
	if err := selfexec.Limit(memory); err != nil {
		return err
	}
	if len(args) != 1 {
		return errors.New("extract-html 只接受一个参数，就是网页的链接")
	}
	final, err := url.Parse(args[0])
	if err != nil {
		return errors.New("网页的链接不合法")
	}
	doc, err := html.Parse(os.Stdin)
	if err != nil {
		return err
	}
	var result extractedHTML
	parser := readability.NewParser()
	article, err := parser.ParseAndMutate(doc, final)
	if err == nil && article.Node != nil {
		result = extractedHTML{Title: strings.TrimSpace(article.Title()), Text: toMarkdown(article.Node, final)}
	}
	out := json.NewEncoder(os.Stdout)
	out.SetEscapeHTML(false)
	return out.Encode(result)
}
