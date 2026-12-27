package postgres

import (
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/bigram"
)

const maxTerms = 32

// 写索引和搜索要用同样的切法，否则搜不到。
func indexTokens(text string) string {
	return strings.Join(bigram.Split(text), " ")
}

// 只用前 maxTerms 个词，因为模型给的查询可能很长，几千个词拼成的查询很大，退回出现任意一个词时还要给大量结果打分。
func searchTerms(text string) ([]string, error) {
	var terms []string
	for _, t := range bigram.Split(text) {
		if len(terms) == maxTerms {
			break
		}
		if !slices.Contains(terms, t) {
			terms = append(terms, t)
		}
	}
	if len(terms) == 0 {
		return nil, port.ErrNoSearchTerms
	}
	return terms, nil
}

func onlyLone(terms []string) bool {
	return !slices.ContainsFunc(terms, func(t string) bool { return !bigram.Lone(t) })
}

// terms 要来自 searchTerms，里面只有文字和数字，直接拼成 tsquery 才不会出现运算符，也不能全都是单个中日韩字。
// 先要求每个词都出现，搜不到时才改成出现任意一个词，因为二元组会切出跨词的组合，只要求任意一个词时误中的多。
// 单个中日韩字不进第一步，见 bigram.Lone，否则多数带单个中日韩字的查询第一步都落空。
func tsqueries(terms []string) []string {
	all := slices.Sorted(slices.Values(terms))
	every := strings.Join(slices.DeleteFunc(slices.Clone(all), bigram.Lone), " & ")
	if anyOf := strings.Join(all, " | "); anyOf != every {
		return []string{every, anyOf}
	}
	return []string{every}
}
