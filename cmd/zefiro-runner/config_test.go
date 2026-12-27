package main

import (
	"strings"
	"testing"
)

func TestUnsafeSettingsStopTheRunnerWithoutRepeatingTheirValue(t *testing.T) {
	valid := map[string]string{
		"ZEFIRO_LOG_LEVEL":           "info",
		"ZEFIRO_RUNNER_URL":          "https://example.invalid",
		"ZEFIRO_RUNNER_TOKEN":        strings.Repeat("a", 32),
		"ZEFIRO_RUNNER_ID":           "runner",
		"ZEFIRO_RUNNER_DATA_DIR":     t.TempDir(),
		"ZEFIRO_RUNNER_CONCURRENCY":  "2",
		"ZEFIRO_RUNNER_IDLE_TIMEOUT": "20m",
		"ZEFIRO_RUNNER_MAX_DURATION": "4h",
		"ZEFIRO_RUNNER_EFFORT":       "high",
		"CLAUDE_CODE_OAUTH_TOKEN":    "fake-claude_token-1",
	}
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{"plain http url", "ZEFIRO_RUNNER_URL", "http://example.invalid"},
		{"claude token with a quote", "CLAUDE_CODE_OAUTH_TOKEN", `fake"token-0123456789`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range valid {
				t.Setenv(k, v)
			}
			t.Setenv(tt.key, tt.value)
			_, err := loadConfig()
			if err == nil {
				t.Fatal("loadConfig accepted it")
			}
			if strings.Contains(err.Error(), tt.value) {
				t.Errorf("the error repeats the value: %v", err)
			}
		})
	}
}
