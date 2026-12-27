package qqmessage

import (
	"strings"
	"testing"
)

func TestFitCutsBeforeAChartInsteadOfThroughIt(t *testing.T) {
	opening := strings.Repeat("开头一段。", 560)
	data := "{\"series\":[{\"data\":[\n" + strings.Repeat("670.53,\n", 600) + "670.53]}]}"
	body := opening + "\n\n```echarts\n" + data + "\n```\n\n结尾一段。"

	if got := fit(body, "后面省略了", BodyRunes); got != opening+"\n\n后面省略了" {
		t.Fatalf("fit kept ...%q, want the text before the chart and the note", ending(got))
	}
}

func TestFitKeepsADiagramWhoseSourceIsLongerThanWhatItDraws(t *testing.T) {
	svg := "```svg\n<svg viewBox=\"0 0 1000 500\">\n" + strings.Repeat("  <rect x=\"10\" y=\"10\" width=\"80\" height=\"40\"/>\n", 120) + "</svg>\n```"
	if got := fit("决策树：\n\n"+svg+"\n\n说明一段。", "后面省略了", BodyRunes); got != "决策树：\n\n"+svg+"\n\n说明一段。" {
		t.Errorf("fit cut a reply whose only long part is an SVG, kept ...%q", ending(got))
	}
	after := strings.Repeat("后面的说明。\n\n", 600)
	got := fit("决策树：\n\n"+svg+"\n\n"+after, "后面省略了", BodyRunes)
	if !strings.HasPrefix(got, "决策树：\n\n"+svg+"\n\n后面的说明。") || !strings.HasSuffix(got, "\n\n后面省略了") {
		t.Errorf("fit kept ...%q, want the whole SVG and the text after it cut short", ending(got))
	}
}

func ending(s string) string {
	r := []rune(s)
	return string(r[max(0, len(r)-30):])
}
