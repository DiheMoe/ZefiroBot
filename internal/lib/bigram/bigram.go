package bigram

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// 中日韩文字之间没有空格，PostgreSQL 的全文检索会把一整句当成一个词，搜其中的两个字就搜不到，所以连续的这类文字切成相邻两个字的组合。
func Split(s string) []string {
	var tokens []string
	var run, word []rune
	flushRun := func() {
		if len(run) == 1 {
			tokens = append(tokens, string(run))
		}
		for i := 0; i+1 < len(run); i++ {
			tokens = append(tokens, string(run[i:i+2]))
		}
		run = run[:0]
	}
	flushWord := func() {
		if len(word) > 0 {
			tokens = append(tokens, strings.ToLower(string(word)))
		}
		word = word[:0]
	}
	for _, r := range s {
		switch {
		case wide(r):
			flushWord()
			run = append(run, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushRun()
			word = append(word, r)
		default:
			flushRun()
			flushWord()
		}
	}
	flushRun()
	flushWord()
	return tokens
}

// Split 只在原文里一个字单独出现时才留下这个字，连在别的字中间的字切进了二元组，所以按单个字找的话大多找不到。
func Lone(token string) bool {
	r, size := utf8.DecodeRuneInString(token)
	return size == len(token) && wide(r)
}

// 长音符号在 Unicode 里不属于片假名，不算进来的话“コーヒー”会被切成单个的字。
func wide(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) || r == 'ー' || r == 'ｰ'
}
