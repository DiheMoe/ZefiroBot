package agent

import "testing"

func TestSensitiveContentIsCaughtWhileOrdinaryNumbersAndNamesPass(t *testing.T) {
	tests := []struct {
		content   string
		sensitive bool
	}{
		{"手机号是 13812345678", true},
		{"电话 +86 138-1234-5678", true},
		{"手机号是 １３８１２３４５６７８", true},
		{"手机号 138.1234.5678", true},
		{"手机号 138·1234·5678", true},
		{"手机 138/1234/5678", true},
		{"手机 138_1234_5678", true},
		{"手机号 138 - 1234 - 5678", true},
		{"身份证号 11010519491231002X", true},
		{"银行卡 6222 0202 0000 1234 567", true},
		{"OpenAI 的 key 是 sk-proj-AbCdEf1234567890XyZ", true},
		{"AWS 的 key 是 AKIAIOSFODNN7EXAMPLE", true},
		{"每周五晚上 9 点开黑", false},
		{"喜欢用 gpt-4o-mini-2024-07-18", false},
		{"2026-12-14 15:30 在北京开会", false},
		{"QQ 群号 123456789", false},
		{"在写 internationalization 相关的代码", false},
	}
	for _, tt := range tests {
		if got := Sensitive(tt.content); got != tt.sensitive {
			t.Errorf("Sensitive(%q) = %v, want %v", tt.content, got, tt.sensitive)
		}
	}
}
