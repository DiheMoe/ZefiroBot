package mcp

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/lib/canonjson"
)

// 规范建议工具名只用这些字符、最长 128 个。
// 工具名会写进帮助里，所以不合这条的工具不收进目录。
var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

func ValidToolName(name string) bool {
	return toolNamePattern.MatchString(name)
}

func FullName(server, tool string) string {
	return server + "." + tool
}

func SplitFullName(full string) (server, tool string, ok bool) {
	server, tool, ok = strings.Cut(full, ".")
	return server, tool, ok && server != "" && tool != ""
}

// ReadOnly 这几项是规范的 annotations，没有声明的已经按规范补上默认值。
// 只有可信的服务的声明才能用来做决定，别的服务可以声明只读却删掉文件。
type Definition struct {
	Name         string
	Title        string
	Description  string
	InputSchema  json.RawMessage
	OutputSchema json.RawMessage
	ReadOnly     bool
	Destructive  bool
	Idempotent   bool
	OpenWorld    bool
}

func (d Definition) Canonical() (string, error) {
	m := map[string]any{
		"name":        d.Name,
		"description": d.Description,
		"annotations": map[string]bool{
			"readOnlyHint":    d.ReadOnly,
			"destructiveHint": d.Destructive,
			"idempotentHint":  d.Idempotent,
			"openWorldHint":   d.OpenWorld,
		},
	}
	if d.Title != "" {
		m["title"] = d.Title
	}
	for key, schema := range map[string]json.RawMessage{"inputSchema": d.InputSchema, "outputSchema": d.OutputSchema} {
		if len(schema) == 0 {
			continue
		}
		canonical, err := canonjson.Canonical(schema)
		if err != nil {
			return "", fmt.Errorf("工具 %s 的 %s：%w", d.Name, key, err)
		}
		m[key] = json.RawMessage(canonical)
	}
	text, err := canonjson.Encode(m)
	if err != nil {
		return "", fmt.Errorf("编码工具 %s 的定义：%w", d.Name, err)
	}
	return string(text), nil
}

func ParseDefinition(text string) (Definition, error) {
	var w struct {
		Name         string          `json:"name"`
		Title        string          `json:"title"`
		Description  string          `json:"description"`
		InputSchema  json.RawMessage `json:"inputSchema"`
		OutputSchema json.RawMessage `json:"outputSchema"`
		Annotations  struct {
			ReadOnly    bool `json:"readOnlyHint"`
			Destructive bool `json:"destructiveHint"`
			Idempotent  bool `json:"idempotentHint"`
			OpenWorld   bool `json:"openWorldHint"`
		} `json:"annotations"`
	}
	if err := json.Unmarshal([]byte(text), &w); err != nil {
		return Definition{}, fmt.Errorf("读取工具的定义：%w", err)
	}
	a := w.Annotations
	return Definition{
		Name:         w.Name,
		Title:        w.Title,
		Description:  w.Description,
		InputSchema:  w.InputSchema,
		OutputSchema: w.OutputSchema,
		ReadOnly:     a.ReadOnly,
		Destructive:  a.Destructive,
		Idempotent:   a.Idempotent,
		OpenWorld:    a.OpenWorld,
	}, nil
}

type Tool struct {
	Name       string
	Definition string
}

type Listing struct {
	Tools        []Tool
	Skipped      int
	FirstSkipped string
}
