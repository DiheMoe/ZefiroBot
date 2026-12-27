package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/lib/canonjson"
)

// default、examples、const 和 enum 的值是数据，不是 schema，所以不在这里面。
var SubschemaKeywords = []string{
	"additionalItems", "additionalProperties", "allOf", "anyOf", "contains", "contentSchema", "else", "if",
	"items", "not", "oneOf", "prefixItems", "propertyNames", "then", "unevaluatedItems", "unevaluatedProperties",
}

// properties 不在这里面，因为只有沿着它才走得到参数，要单独处理。
// dependencies 的值也可能是属性名的列表，这时没有子 schema。
var SubschemaMapKeywords = []string{"$defs", "definitions", "dependencies", "dependentSchemas", "patternProperties"}

var proseKeywords = []string{"description", "title", "examples"}

// 要沿着子 schema 的关键字往下走，否则名叫 title 或者 description 的参数会被当成说明去掉。
func CompactSchema(schema json.RawMessage) (json.RawMessage, error) {
	v, err := decodeSchema(schema)
	if err != nil {
		return nil, err
	}
	compactNode(v)
	return canonjson.Encode(v)
}

func decodeSchema(schema json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(schema))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("读取 schema：%w", err)
	}
	return v, nil
}

func compactNode(v any) {
	node, ok := v.(map[string]any)
	if !ok {
		return
	}
	for _, key := range proseKeywords {
		delete(node, key)
	}
	for _, key := range SubschemaKeywords {
		if list, ok := node[key].([]any); ok {
			for _, sub := range list {
				compactNode(sub)
			}
			continue
		}
		compactNode(node[key])
	}
	for _, key := range append([]string{"properties"}, SubschemaMapKeywords...) {
		if subs, ok := node[key].(map[string]any); ok {
			for _, sub := range subs {
				compactNode(sub)
			}
		}
	}
}

type Param struct {
	Name     string
	Type     string
	Required bool
}

func Params(schema json.RawMessage) ([]Param, error) {
	v, err := decodeSchema(schema)
	if err != nil {
		return nil, err
	}
	root, _ := v.(map[string]any)
	props, _ := root["properties"].(map[string]any)
	required := map[string]bool{}
	if list, ok := root["required"].([]any); ok {
		for _, name := range list {
			if s, ok := name.(string); ok {
				required[s] = true
			}
		}
	}
	params := make([]Param, 0, len(props))
	for name, prop := range props {
		params = append(params, Param{Name: name, Type: typeOf(prop), Required: required[name]})
	}
	for name := range required {
		if _, ok := props[name]; !ok {
			params = append(params, Param{Name: name, Required: true})
		}
	}
	slices.SortFunc(params, func(a, b Param) int {
		if a.Required != b.Required {
			if a.Required {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return params, nil
}

func typeOf(prop any) string {
	node, _ := prop.(map[string]any)
	switch t := node["type"].(type) {
	case string:
		return t
	case []any:
		var names []string
		for _, n := range t {
			if s, ok := n.(string); ok {
				names = append(names, s)
			}
		}
		return strings.Join(names, " | ")
	}
	return ""
}
