package dice

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

//go:embed help.md
var help string

// 上限防止有人用超大的参数让机器人算很久、回一条超长的消息。
const (
	maxDice   = 100
	minFaces  = 2
	maxFaces  = 1000
	maxListed = 20
	maxMod    = 1000
)

var (
	bounds = fmt.Sprintf("骰子最多 %d 个，面数从 %d 到 %d，修正值从 -%d 到 %d，可以省略。", maxDice, minFaces, maxFaces, maxMod, maxMod)
	usage  = "用法：骰子 2d6+3，表示掷两个六面骰再加 3。" + bounds
)

func New() plugin.Plugin {
	return plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               "dice",
			Name:             "骰子",
			Summary:          "掷骰子，例如“骰子 2d6”",
			Help:             help,
			Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{
			{Names: []string{"骰子", "roll"}, Permission: plugin.Everyone, Kind: plugin.RecognizableArgs(isExpression), Run: roll},
		},
		Tools: []plugin.Tool{{
			Name:        "dice_roll",
			Description: "用户要掷骰子、抽签或者随机点数时调用，不要自己编。",
			Params: []plugin.Param{{
				Name:        "expr",
				Description: "骰子表达式，例如 3d6+2、d20。" + bounds,
				Type:        plugin.ParamString,
				Required:    true,
			}},
			Returns:    `{"points": 每个骰子的点数的数组, "modifier", "total": 加上修正值的总数}`,
			Permission: plugin.Everyone,
			Run:        rollTool,
		}},
	}
}

type throw struct {
	count int
	faces int
	mod   int
}

func parse(args string) (throw, bool) {
	t, ok := parseSyntax(args)
	if !ok || t.count < 1 || t.count > maxDice || t.faces < minFaces || t.faces > maxFaces || t.mod < -maxMod || t.mod > maxMod {
		return throw{}, false
	}
	return t, true
}

// parseSyntax 不检查个数、面数和修正值的范围，这样超出范围的写法也算骰子命令，由 roll 回复用法。
func parseSyntax(args string) (throw, bool) {
	s := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(args), " ", ""))
	if s == "" {
		return throw{1, 6, 0}, true
	}
	t := throw{count: 1, faces: 6}
	if i := strings.LastIndexAny(s, "+-"); i >= 0 {
		digits, ok := number(s[i+1:])
		if !ok {
			return throw{}, false
		}
		t.mod = digits
		if s[i] == '-' {
			t.mod = -digits
		}
		s = s[:i]
		if s == "" {
			return t, true
		}
	}
	count, faces, ok := strings.Cut(s, "d")
	if !ok {
		return throw{}, false
	}
	if count != "" {
		if t.count, ok = number(count); !ok {
			return throw{}, false
		}
	}
	t.faces, ok = number(faces)
	return t, ok
}

func number(s string) (int, bool) {
	n, err := strconv.ParseUint(s, 10, 63)
	return int(n), err == nil
}

func isExpression(_ context.Context, call plugin.Call) (bool, error) {
	_, ok := parseSyntax(call.Args)
	return ok, nil
}

func roll(_ context.Context, call plugin.Call) (plugin.Reply, error) {
	text, _, _ := throwDice(call.Args)
	return plugin.Reply{Text: text}, nil
}

func rollTool(_ context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Expr string `json:"expr"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 dice_roll 的参数：%w", err)
	}
	text, o, ok := throwDice(args.Expr)
	if !ok {
		return plugin.ToolReply{Text: text, Error: true}, nil
	}
	data, err := json.Marshal(o)
	return plugin.ToolReply{Text: text, Data: data}, err
}

type outcome struct {
	Points   []int `json:"points"`
	Modifier int   `json:"modifier"`
	Total    int   `json:"total"`
}

func throwDice(expr string) (string, outcome, bool) {
	t, ok := parse(expr)
	if !ok {
		return usage, outcome{}, false
	}
	o := outcome{Points: make([]int, t.count), Modifier: t.mod}
	points := make([]string, t.count)
	sum := 0
	for i := range points {
		n := rand.IntN(t.faces) + 1
		sum += n
		o.Points[i] = n
		points[i] = strconv.Itoa(n)
	}
	// 回复里的表达式由解析出的数字重新拼出，不原样带上用户的输入。
	name := fmt.Sprintf("%dd%d", t.count, t.faces)
	if t.mod != 0 {
		name += fmt.Sprintf("%+d", t.mod)
	}
	total := sum + t.mod
	o.Total = total
	var text string
	switch {
	case t.count > maxListed && t.mod != 0:
		text = fmt.Sprintf("点数合计 %d，修正 %+d，总和 %d", sum, t.mod, total)
	case t.count > maxListed:
		text = fmt.Sprintf("总和 %d", total)
	case t.mod != 0:
		sign, abs := "+", t.mod
		if t.mod < 0 {
			sign, abs = "-", -t.mod
		}
		text = fmt.Sprintf("%s %s %d = %d", strings.Join(points, " + "), sign, abs, total)
	case t.count == 1:
		text = points[0]
	default:
		text = fmt.Sprintf("%s = %d", strings.Join(points, " + "), total)
	}
	return name + "：" + text, o, true
}
