package agent

import (
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestStoredFingerprintsStayValidSoThinkingAlreadyInTheLogIsNotDropped(t *testing.T) {
	tools := []ToolDecl{{
		Name:        "web_search",
		Description: "在网上搜索",
		Params: []plugin.Param{
			{Name: "query", Description: "要搜的内容", Type: plugin.ParamString, Required: true},
			{Name: "time_range", Description: "时间范围", Type: plugin.ParamString, Enum: []string{"day", "week"}},
		},
	}}

	got := Fingerprint("平台提示", tools, ImagesSupported, 0, 7, "claude-x")
	rewritten := Fingerprint("平台提示", tools, ImagesSupported, 1, 7, "claude-x")

	if got != "deaa0c335f4d32e5" || rewritten == got {
		t.Fatalf("fingerprints = %q and %q after the adapter rewrites its requests, want the stored deaa0c335f4d32e5 and a different one", got, rewritten)
	}
}
