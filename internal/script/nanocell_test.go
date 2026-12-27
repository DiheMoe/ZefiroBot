//go:build nanocell

package script_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/script"
	"github.com/DiheMoe/ZefiroBot/internal/script/nanocell"
	api "github.com/DiheMoe/ZefiroBot/protocol/script"
)

func init() { engine = nanocellForToolsEngine{} }

// 没有声明工具的脚本留给替身，这样 server_test.go 里的测试照样能运行。
type nanocellForToolsEngine struct{ fakeEngine }

func (e nanocellForToolsEngine) Exec(p script.Program, call script.CallTool) (script.Outcome, error) {
	if len(p.Tools) == 0 {
		return e.fakeEngine.Exec(p, call)
	}
	n, err := nanocell.New()
	if err != nil {
		return script.Outcome{}, err
	}
	return n.Exec(p, call)
}

var search = api.Tool{Name: "web_search", Params: []api.Param{{Name: "limit"}, {Name: "query", Required: true}}}

func (c *client) answerCallsUntilDone(answer func(api.Call) api.CallResult) api.Done {
	c.t.Helper()
	for {
		m := c.next()
		if m.Done != nil {
			return *m.Done
		}
		r := answer(*m.Call)
		r.ID = m.Call.ID
		c.send(r)
	}
}

func noCalls(api.Call) api.CallResult { return api.CallResult{Error: "这个测试不该调用工具"} }

func TestToolCallsRunTogetherAndReturnTheirData(t *testing.T) {
	c := start(t, startServer(t), `import asyncio
rows = await asyncio.gather(*[web_search(f"第 {i} 个", limit=i) for i in range(8)])
print([r["n"] for r in rows])`, search)
	var calls []api.Call
	for len(calls) < 8 {
		m := c.next()
		if m.Call == nil {
			t.Fatalf("只收到 %d 个调用脚本就结束了：%+v", len(calls), m.Done)
		}
		calls = append(calls, *m.Call)
	}
	for _, call := range calls {
		var args struct {
			Query string
			Limit int
		}
		if err := json.Unmarshal(call.Args, &args); err != nil || args.Query != fmt.Sprintf("第 %d 个", args.Limit) {
			t.Fatalf("参数是 %s", call.Args)
		}
		c.send(api.CallResult{ID: call.ID, Data: json.RawMessage(fmt.Sprintf(`{"n":%d}`, args.Limit*10))})
	}
	if done := c.answerCallsUntilDone(noCalls); done.Status != api.Finished || done.Output != "[0, 10, 20, 30, 40, 50, 60, 70]\n" {
		t.Errorf("得到 %+v", done)
	}
}

func TestLargeResultsThatArriveTogetherDoNotCrashTheScript(t *testing.T) {
	c := start(t, startServer(t), `import asyncio
rows = await asyncio.gather(*[web_search(str(i)) for i in range(4)])
print(sum(len(r) for r in rows))`, search)
	row := `{"title":"标题标题标题","url":"https://example.com/a","n":12345}`
	page := json.RawMessage("[" + strings.Repeat(row+",", 1<<20/len(row)-1) + row + "]")
	done := c.answerCallsUntilDone(func(api.Call) api.CallResult { return api.CallResult{Data: page} })
	if done.Status != api.Finished || done.Output != fmt.Sprintln(4*(1<<20/len(row))) {
		t.Errorf("得到 %+v", done)
	}
}

func TestAFailedCallRaisesAnErrorThatPointsAtTheScriptsOwnLine(t *testing.T) {
	c := start(t, startServer(t), `try:
    await web_search("一")
except RuntimeError as e:
    print("接住了", e)
await web_search("二")`, search)
	done := c.answerCallsUntilDone(func(api.Call) api.CallResult { return api.CallResult{Error: "被限流了"} })
	want := "Traceback (most recent call last):\n  File \"main.py\", line 5, in <module>\n    await web_search(\"二\")\n    ~~~~~~~~~~~~~~~~~~~~~\nRuntimeError: 被限流了"
	if done.Status != api.Failed || done.Output != "接住了 被限流了\n" || done.Error != want {
		t.Errorf("得到 %+v", done)
	}
}

func TestAScriptReachesNeitherTheNetworkNorTheContainer(t *testing.T) {
	c := start(t, startServer(t), `import requests
def attempt(f):
    try:
        print("成功", f())
    except Exception as e:
        print("失败", e)
attempt(lambda: requests.get("http://example.com/").status_code)
attempt(lambda: open("/etc/passwd").read())
attempt(lambda: open("/proc/self/environ").read())`, search)
	done := c.answerCallsUntilDone(noCalls)
	lines := strings.Split(strings.TrimSpace(done.Output), "\n")
	if done.Status != api.Finished || len(lines) != 3 {
		t.Fatalf("得到 %+v", done)
	}
	if !strings.Contains(lines[0], "blocked by network policy") {
		t.Errorf("联网的结果是 %q", lines[0])
	}
	if strings.Contains(done.Output, "成功") {
		t.Errorf("得到 %s", done.Output)
	}
}

func TestAScriptOverItsMemoryOrCPULimitEndsWhileAnotherFinishes(t *testing.T) {
	addr := startServer(t)
	endless := start(t, addr, "while True:\n    pass", search)
	hungry := start(t, addr, "x = []\nwhile True:\n    x.append('a' * 1000000)", search)
	if done := hungry.answerCallsUntilDone(noCalls); done.Status != api.Failed || !strings.Contains(done.Error, "MemoryError") {
		t.Errorf("占内存的脚本得到 %+v", done)
	}
	other := start(t, addr, "print(6 * 7)", search)
	if done := other.answerCallsUntilDone(noCalls); done.Status != api.Finished || done.Output != "42\n" {
		t.Errorf("另一段脚本得到 %+v", done)
	}
	if done := endless.answerCallsUntilDone(noCalls); done.Status != api.CPUSpent {
		t.Errorf("死循环得到 %+v", done)
	}
}
