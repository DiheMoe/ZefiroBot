package redact

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestSecretsNeverReachTheLogButTokenCountsDo(t *testing.T) {
	const secret = "sk-ant-oat01-AbCdEf_0123456789-xyz"
	var out bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{ReplaceAttr: ReplaceAttr(secret)}))
	logger.Info("调用",
		"accessToken", "named-secret",
		"DATABASE_PASSWORD", "named-secret",
		"error", fmt.Errorf("调用失败：%s", secret),
		"stderr", "环境里有 "+secret,
		"request", struct{ Header string }{"Bearer " + secret},
		"input_tokens", 1234,
	)

	if log := out.String(); strings.Contains(log, secret) || strings.Contains(log, "named-secret") || !strings.Contains(log, `"input_tokens":1234`) {
		t.Fatalf("log = %s, want every secret hidden and the token count kept", log)
	}
}

func TestALongerSecretIsHiddenWholeWhenAShorterSecretIsPartOfIt(t *testing.T) {
	const short, long = "abcdefgh12", "abcdefgh12-ijklmnop-qrstuvwx"
	text := "auth " + long + " key " + short
	want := "auth " + Hidden + " key " + Hidden
	for _, order := range [][]string{{short, long}, {long, short}} {
		if got := Secrets(text, order...); got != want {
			t.Errorf("Secrets with %q = %q, want %q", order, got, want)
		}
	}
	if got := Replace(text, []string{long}, []string{short}); got != want {
		t.Errorf("Replace with the longer secret and the shorter word = %q, want %q", got, want)
	}
}

func TestAWordAfterAPercentEscapeIsHiddenButAWordAfterAPercentSignWithoutTwoHexDigitsIsKept(t *testing.T) {
	const word = "abcdefgh12"
	tests := []struct{ text, want string }{
		{"https%3A%2F%2Fmcp.example.com%2F" + word, "https%3A%2F%2Fmcp.example.com%2F" + Hidden},
		{"https%3a%2f%2fmcp.example.com%2f" + word, "https%3a%2f%2fmcp.example.com%2f" + Hidden},
		{"100%zz" + word, "100%zz" + word},
		{"100%2z" + word, "100%2z" + word},
	}
	for _, tt := range tests {
		if got := Replace(tt.text, nil, []string{word}); got != tt.want {
			t.Errorf("Replace(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestAWordRightAfterAJSONEscapeIsHidden(t *testing.T) {
	const word = "abcdefgh12"
	for _, before := range []string{`\n`, `\t`, `\\n`, `\u003d`, `\\u003D`} {
		if got, want := Replace(`{"error":"key`+before+word+`"}`, nil, []string{word}), `{"error":"key`+before+Hidden+`"}`; got != want {
			t.Errorf("Replace after %s = %s, want %s", before, got, want)
		}
	}
}

func TestASecretIsHiddenHoweverItsCharactersAreEscapedInJSON(t *testing.T) {
	const secret = `ab/cd="efgh`
	tests := []struct{ text, want string }{
		{`{"echo":"ab\/cd\u003d\"efgh"}`, `{"echo":"` + Hidden + `"}`},
		{`出错了：{"echo":"\u0061b\u002Fcd=\u0022efgh"}`, `出错了：{"echo":"` + Hidden + `"}`},
		{`{"inner":"{\"echo\":\"ab\\/cd\\u003d\\\"efgh\"}"}`, `{"inner":"{\"echo\":\"` + Hidden + `\"}"}`},
		{`{"path":"ab\/cd","n":"\u003d"}`, `{"path":"ab\/cd","n":"\u003d"}`},
	}
	for _, tt := range tests {
		if got := Secrets(tt.text, secret); got != tt.want {
			t.Errorf("Secrets(%s) = %s, want %s", tt.text, got, tt.want)
		}
	}
}
