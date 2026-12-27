package mcp

import (
	"cmp"
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/lib/bigram"
)

type Candidate struct {
	Server            string
	ServerDescription string
	Tool              Definition
}

func (c Candidate) FullName() string {
	return FullName(c.Server, c.Tool.Name)
}

func Search(query string, candidates []Candidate) []Candidate {
	query = strings.TrimSpace(query)
	words := slices.Compact(slices.Sorted(slices.Values(bigram.Split(query))))
	type scored struct {
		Candidate
		score int
	}
	var found []scored
	for _, c := range candidates {
		score := 0
		if query == c.FullName() || query == c.Tool.Name {
			score += 1000
		}
		name, title, description := strings.ToLower(c.FullName()), strings.ToLower(c.Tool.Title), strings.ToLower(c.Tool.Description)
		serverDescription := strings.ToLower(c.ServerDescription)
		for _, w := range words {
			if strings.Contains(name, w) {
				score += 3
			}
			if strings.Contains(title, w) {
				score += 2
			}
			if strings.Contains(description, w) {
				score++
			}
			if strings.Contains(serverDescription, w) {
				score++
			}
		}
		if score > 0 {
			found = append(found, scored{c, score})
		}
	}
	slices.SortStableFunc(found, func(a, b scored) int {
		return cmp.Or(b.score-a.score, strings.Compare(a.FullName(), b.FullName()))
	})
	out := make([]Candidate, len(found))
	for i, f := range found {
		out[i] = f.Candidate
	}
	return out
}
