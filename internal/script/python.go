package script

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	api "github.com/DiheMoe/ZefiroBot/protocol/script"
)

const (
	hostNamespace = "zefiro"
	programFile   = "main.py"
)

const pythonHead = `import ptc as _zefiro_ptc
def _zefiro_data(reply):
    if not reply["ok"]:
        raise RuntimeError(reply["error"])
    return reply["data"]
`

// wrap 在脚本前面给每个工具定义一个同名的函数，失败时抛出异常，成功时直接返回数据。
// 不定义的话，脚本拿到的是 {"ok", "data", "error"}，模型忘了检查 ok 时会把失败当成结果。
func wrap(code string, tools []api.Tool) (program string, added int) {
	var b strings.Builder
	b.WriteString(pythonHead)
	for _, t := range tools {
		// Python 不允许没有默认值的参数排在有默认值的后面。
		params := slices.Clone(t.Params)
		slices.SortStableFunc(params, func(a, b api.Param) int {
			switch {
			case a.Required == b.Required:
				return 0
			case a.Required:
				return -1
			}
			return 1
		})
		signature, args := make([]string, len(params)), make([]string, len(params))
		for i, p := range params {
			signature[i] = p.Name
			if !p.Required {
				signature[i] += "=None"
			}
			args[i] = fmt.Sprintf("%q: %s", p.Name, p.Name)
		}
		fmt.Fprintf(&b, "async def %s(%s):\n", t.Name, strings.Join(signature, ", "))
		fmt.Fprintf(&b, "    return _zefiro_data(await _zefiro_ptc.%s.%s(**{k: v for k, v in {%s}.items() if v is not None}))\n",
			hostNamespace, t.Name, strings.Join(args, ", "))
	}
	added = strings.Count(b.String(), "\n")
	// nanocell 会把最后一行表达式的值转成 JSON，值太大时跑完的脚本会变成失败，所以在最后加一行。
	return b.String() + code + "\nNone\n", added
}

var framePattern = regexp.MustCompile(`^(  File "` + regexp.QuoteMeta(programFile) + `", line )(\d+)(.*)$`)

// unwrapTrace 把报错里的行号改成模型写的代码里的行号，去掉 wrap 加的函数的那几层。
func unwrapTrace(trace string, added int) string {
	var kept []string
	skipping := false
	for line := range strings.SplitSeq(trace, "\n") {
		if m := framePattern.FindStringSubmatch(line); m != nil {
			n, err := strconv.Atoi(m[2])
			skipping = err == nil && n <= added
			if !skipping {
				kept = append(kept, m[1]+strconv.Itoa(n-added)+m[3])
			}
			continue
		}
		skipping = skipping && strings.HasPrefix(line, "    ")
		if !skipping {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}
