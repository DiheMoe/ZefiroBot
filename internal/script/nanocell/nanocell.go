//go:build nanocell

package nanocell

/*
#cgo LDFLAGS: -L/usr/local/lib -lnanocell_ffi -Wl,-rpath,/usr/local/lib
#include "nanocell_ffi.h"

extern void zefiroCallTool(void* user, uint8_t* meta, size_t metaLen, uint8_t* binary, size_t binaryLen, NanocellCancelToken* cancel, NanocellReplySink* reply);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"github.com/DiheMoe/ZefiroBot/internal/script"
)

const (
	scriptMemory = 32 << 20
	workers      = 2
)

// 一个进程只运行一段脚本，所以回调要用的函数放在包变量里，不经过 C 库传递 Go 的指针。
var callTool script.CallTool

type Engine struct{}

// New 在头文件和装着的 C 库版本不一致时返回错误，因为它的接口每个版本都可能不兼容。
func New() (Engine, error) {
	if got := uint32(C.nanocell_ffi_abi_version()); got != C.NANOCELL_FFI_ABI_VERSION {
		return Engine{}, fmt.Errorf("nanocell 的接口版本是 %d，编译时用的是 %d", got, uint32(C.NANOCELL_FFI_ABI_VERSION))
	}
	return Engine{}, nil
}

func (Engine) Exec(p script.Program, call script.CallTool) (script.Outcome, error) {
	callTool = call
	var failure C.NanocellBuffer

	config, configLen := encode(map[string]any{"aotCache": false, "workerThreads": workers, "wasmDir": "/nonexistent"})
	runtime := C.nanocell_runtime_create(config, configLen, &failure)
	if runtime == nil {
		return script.Outcome{}, fmt.Errorf("创建 nanocell 的运行时：%s", take(failure))
	}

	// 网络默认是放开的，要明确关掉。
	config, configLen = encode(map[string]any{
		"vfsBackend":                "memory",
		"registerShellInterpreters": false,
		"networkPolicy":             map[string]any{"allowNetwork": false},
	})
	session := C.nanocell_session_create(runtime, config, configLen, &failure)
	if session == nil {
		return script.Outcome{}, fmt.Errorf("创建 nanocell 的会话：%s", take(failure))
	}

	tools := make([]map[string]any, len(p.Tools))
	for i, name := range p.Tools {
		tools[i] = map[string]any{"name": name, "description": name, "inputSchema": map[string]any{"type": "object"}}
	}
	config, configLen = encode(map[string]any{
		"mode":         "replace",
		"parseOptions": map[string]any{"defaultNamespace": p.Namespace},
		"tools":        tools,
	})
	if C.nanocell_session_ptc_set_tools(session, config, configLen, &failure) != C.NANOCELL_OK {
		return script.Outcome{}, fmt.Errorf("声明脚本能用的工具：%s", take(failure))
	}
	if C.nanocell_session_ptc_set_handler(session, C.NanocellPtcCallback(C.zefiroCallTool), nil) != C.NANOCELL_OK {
		return script.Outcome{}, errors.New("注册工具的回调失败")
	}

	config, configLen = encode(map[string]any{
		"runtime":          "py",
		"code":             p.Source,
		"filename":         p.File,
		"timeoutMs":        p.Timeout.Milliseconds(),
		"memoryLimitBytes": scriptMemory,
		"maxOutputBytes":   p.OutputLimit,
	})
	var out C.NanocellExecOutput
	if C.nanocell_session_exec(runtime, session, config, configLen, nil, 0, nil, nil, nil, &out, &failure) != C.NANOCELL_OK {
		return script.Outcome{}, fmt.Errorf("运行脚本：%s", take(failure))
	}
	var meta struct {
		Error           string `json:"error"`
		TimedOut        bool   `json:"timedOut"`
		StdoutTruncated bool   `json:"stdoutTruncated"`
		StderrTruncated bool   `json:"stderrTruncated"`
	}
	if err := json.Unmarshal([]byte(take(out.meta_json)), &meta); err != nil {
		return script.Outcome{}, fmt.Errorf("解析 nanocell 的结果：%w", err)
	}
	stdout, stderr := take(out.stdout_bytes), take(out.stderr_bytes)
	// nanocell 把脚本的报错也写在标准错误的最后，截断以后分不出从哪里开始是报错。
	stderr = strings.TrimSuffix(strings.TrimSuffix(stderr, "\n"), meta.Error)
	if meta.StderrTruncated && meta.Error != "" {
		stderr = ""
	}
	return script.Outcome{
		Output:    stdout + stderr,
		Truncated: meta.StdoutTruncated || meta.StderrTruncated,
		Error:     meta.Error,
		TimedOut:  meta.TimedOut,
	}, nil
}

//export zefiroCallTool
func zefiroCallTool(_ unsafe.Pointer, meta *C.uint8_t, metaLen C.size_t, binary *C.uint8_t, binaryLen C.size_t, cancel *C.NanocellCancelToken, reply *C.NanocellReplySink) {
	var invocation struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(C.GoBytes(unsafe.Pointer(meta), C.int(metaLen)), &invocation); err != nil {
		fail(reply, "读不懂这次调用的参数。")
		return
	}
	data, failure := callTool(invocation.Name, invocation.Args)
	if failure != "" {
		fail(reply, failure)
		return
	}
	p, n := view(data)
	C.nanocell_reply_set_json(reply, p, n)
}

func fail(reply *C.NanocellReplySink, text string) {
	p, n := view([]byte(text))
	C.nanocell_reply_set_error(reply, p, n)
}

// 返回的指针只能用在紧接着的一次 C 调用里。
func view(b []byte) (*C.uint8_t, C.size_t) {
	return (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(b))), C.size_t(len(b))
}

// v 由这个文件构造，里面只有字符串、整数、布尔值、切片和 map，编码不会失败。
func encode(v map[string]any) (*C.uint8_t, C.size_t) {
	b, _ := json.Marshal(v)
	return view(b)
}

func take(b C.NanocellBuffer) string {
	defer C.nanocell_buffer_free(b)
	return C.GoStringN((*C.char)(unsafe.Pointer(b.ptr)), C.int(b.len))
}
