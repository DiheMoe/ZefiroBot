package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/http/httpguts"

	mcprules "github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
)

type headerParam struct {
	path []string
	name string
}

// 规范要求客户端整个不用 x-mcp-header 不合法的工具，所以有一处不合法就返回错误。
func headerParams(schema json.RawMessage) ([]headerParam, error) {
	var root map[string]any
	if err := json.Unmarshal(schema, &root); err != nil || root == nil {
		return nil, errors.New("inputSchema 不是 JSON 对象")
	}
	var params []headerParam
	seen := map[string]bool{}
	// 只有从根经由一串 properties 走到的参数可以标 x-mcp-header，标在 items、anyOf、$defs 之类下面的都不合法。
	var walk func(schema any, path []string, reachable bool) error
	walk = func(schema any, path []string, reachable bool) error {
		n, ok := schema.(map[string]any)
		if !ok {
			return nil
		}
		if v, ok := n["x-mcp-header"]; ok {
			name, _ := v.(string)
			where := strings.Join(path, ".")
			typ, _ := n["type"].(string)
			switch {
			case !reachable || len(path) == 0:
				return fmt.Errorf("x-mcp-header %q 不在从根经由 properties 走到的参数上", clip(name))
			case !httpguts.ValidHeaderFieldName(name):
				return fmt.Errorf("参数 %s 的 x-mcp-header %q 不能用作请求头的名字", clip(where), clip(name))
			case typ != "string" && typ != "integer" && typ != "boolean":
				return fmt.Errorf("参数 %s 标了 x-mcp-header，类型却不是 string、integer 或 boolean", clip(where))
			case seen[strings.ToLower(name)]:
				return fmt.Errorf("x-mcp-header %q 重复了", clip(name))
			}
			seen[strings.ToLower(name)] = true
			params = append(params, headerParam{path: path, name: name})
		}
		props, _ := n["properties"].(map[string]any)
		for prop, sub := range props {
			if err := walk(sub, append(slices.Clip(path), prop), reachable); err != nil {
				return err
			}
		}
		for _, k := range mcprules.SubschemaKeywords {
			subs, ok := n[k].([]any)
			if !ok {
				subs = []any{n[k]}
			}
			for _, sub := range subs {
				if err := walk(sub, nil, false); err != nil {
					return err
				}
			}
		}
		for _, k := range mcprules.SubschemaMapKeywords {
			subs, _ := n[k].(map[string]any)
			for _, sub := range subs {
				if err := walk(sub, nil, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(root, nil, true); err != nil {
		return nil, err
	}
	return params, nil
}

func paramHeaders(params []headerParam, args json.RawMessage) http.Header {
	header := http.Header{}
	for _, p := range params {
		if v, ok := argument(args, p.path); ok {
			header.Set("Mcp-Param-"+p.name, headerValue(v))
		}
	}
	return header
}

// 取不到能写进请求头的值时不报错，交给服务按参数校验。
func argument(args json.RawMessage, path []string) (string, bool) {
	raw := args
	for _, key := range path {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil {
			return "", false
		}
		if raw = obj[key]; raw == nil {
			return "", false
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return "", false
	}
	switch v := v.(type) {
	case string:
		return v, true
	case bool:
		return strconv.FormatBool(v), true
	case json.Number:
		// 规范要求整数写成十进制，42.0 和 4.2e1 都写成 42。
		if f, err := v.Float64(); err == nil && f == math.Trunc(f) && math.Abs(f) <= 1<<53-1 {
			return strconv.FormatInt(int64(f), 10), true
		}
		return v.String(), true
	}
	return "", false
}

// Mcp-Name 和 Mcp-Param-* 的值只能是可见的 ASCII、空格和制表符，开头和结尾也不能是空白，别的值按规范包成 =?base64?…?=。
// 本身就长得像这种包装的值也要包，否则服务会把它当成编码过的。
func headerValue(v string) string {
	wrapped := strings.HasPrefix(v, "=?base64?") && strings.HasSuffix(v, "?=")
	plain := !wrapped && strings.Trim(v, " \t") == v
	for i := 0; plain && i < len(v); i++ {
		plain = v[i] == '\t' || v[i] >= 0x20 && v[i] <= 0x7e
	}
	if plain {
		return v
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(v)) + "?="
}
