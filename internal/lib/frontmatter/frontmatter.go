package frontmatter

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	ErrMissing = errors.New("开头没有用两行 --- 包起来的 frontmatter")
	ErrInvalid = errors.New("frontmatter 不是合法的 YAML 映射")
)

// text 里的换行必须已经是 \n。
func Split(text string) (frontmatter, body string, ok bool) {
	first, rest, found := strings.Cut(text, "\n")
	if !found || !fence(first) {
		return "", "", false
	}
	for end := 0; ; {
		line, after, more := strings.Cut(rest[end:], "\n")
		if fence(line) {
			return rest[:end], after, true
		}
		if !more {
			return "", "", false
		}
		end += len(line) + 1
	}
}

func fence(line string) bool {
	return strings.TrimRight(line, " \t") == "---"
}

func Parse(text string) (map[string]any, error) {
	raw, _, ok := Split(text)
	if !ok {
		return nil, ErrMissing
	}
	fields, err := decodeRepairing(raw)
	if err != nil {
		return nil, fmt.Errorf("%w：%s", ErrInvalid, located(raw, err))
	}
	return fields, nil
}

// 手写的描述里常有没加引号的“冒号加空格”，解析失败时给顶层这样的值加上引号再解析一次，Agent Skills 规范的客户端指南和 Codex 都这样修复。
// 修过以后仍然失败时返回修过的这一次的错误，修掉冒号以后剩下的才是要人改的。
func decodeRepairing(raw string) (map[string]any, error) {
	fields, err := decode(raw)
	if err == nil {
		return fields, nil
	}
	if fixed, changed := quoteColons(raw); changed {
		return decode(fixed)
	}
	return nil, err
}

// raw 从全文的第 2 行开始，前面补上第 1 行的换行，go-yaml 在原因里提到的行号就是全文的行号，例如重复的键报的 already defined at line 2。
func decode(raw string) (map[string]any, error) {
	var fields map[string]any
	if err := yaml.Unmarshal([]byte("\n"+raw), &fields); err != nil {
		return nil, err
	}
	return fields, nil
}

// 找出错的行要把前几行逐个解析一次，花的时间随行数的平方增长，frontmatter 一般只有几行，太长时不找。
const maxLocatedLines = 200

var yamlPrefix = regexp.MustCompile(`^(yaml: )?(line \d+: )?`)

// go-yaml 自己报的行号常常是出错的那一块开始的地方，例如整个映射的第一行，所以去掉它另找。
// 最长的能解析的前几行的下一行就是出错的行，行号从全文的第 1 行，也就是开头的 --- 算起。
// 前几行要拿全文修过冒号的版本去试，单独修前几行会给后面接着续行的那一行加上引号，出错的行就报晚了一行。
func located(raw string, err error) string {
	reason := err.Error()
	var typeErr *yaml.TypeError
	if errors.As(err, &typeErr) && len(typeErr.Errors) > 0 {
		reason = typeErr.Errors[0]
	}
	reason = yamlPrefix.ReplaceAllString(reason, "")
	lines := strings.Split(raw, "\n")
	if len(lines) > maxLocatedLines {
		return reason
	}
	fixed, _ := quoteColons(raw)
	fixedLines := strings.Split(fixed, "\n")
	good := len(lines) - 1
	for good > 0 && !parses(lines[:good]) && !parses(fixedLines[:good]) {
		good--
	}
	return fmt.Sprintf("第 %d 行，%s", good+2, reason)
}

func parses(lines []string) bool {
	_, err := decode(strings.Join(lines, "\n"))
	return err == nil
}

var topLevelValue = regexp.MustCompile(`^([A-Za-z0-9_-]+):[ \t]+(.+?)[ \t]*$`)

// 以这些字符开头的值已经是引号、块、流式集合、锚点、别名、标签或者注释，不是普通的字符串。
const markedValue = "\"'|>[{&*!#%@`"

// 后面接着续行的那一行不加引号，加了引号的值后面接不了续行，加上以后报的错会指到没写错的续行上。
func quoteColons(raw string) (string, bool) {
	lines := strings.Split(raw, "\n")
	changed := false
	for i, line := range lines {
		m := topLevelValue.FindStringSubmatch(line)
		if m == nil || strings.ContainsRune(markedValue, rune(m[2][0])) || !strings.Contains(m[2]+" ", ": ") {
			continue
		}
		if i+1 < len(lines) && continues(lines[i+1]) {
			continue
		}
		lines[i] = m[1] + ": '" + strings.ReplaceAll(m[2], "'", "''") + "'"
		changed = true
	}
	return strings.Join(lines, "\n"), changed
}

func continues(line string) bool {
	trimmed := strings.TrimLeft(line, " \t")
	return trimmed != line && trimmed != "" && trimmed[0] != '#'
}
