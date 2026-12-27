package agent

import (
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
)

const skillCatalogTitle = "[技能目录，需要时用 read_skill 读技能的正文]"

// 模型只在一段的开头看到技能目录，所以 enabled 和它不同时要追加开始条目，换掉整个目录。
func UpdateSkills(entries []Entry, enabled []skill.Summary) (Start, bool) {
	start, kept, recent := segment(entries)
	if slices.Equal(start.Skills, enabled) {
		return Start{}, false
	}
	start.FirstKept, start.Skills = append(kept, recent...)[0].Seq, enabled
	return start, true
}

func ToldSkills(entries []Entry) []skill.Summary {
	start, _, _ := segment(entries)
	return start.Skills
}

func skillCatalogBlock(skills []skill.Summary) string {
	if len(skills) == 0 {
		return ""
	}
	lines := make([]string, len(skills))
	for i, s := range skills {
		lines[i] = "- " + s.Name + "：" + s.Description
	}
	return skillCatalogTitle + "\n" + strings.Join(lines, "\n")
}

func SkillCatalogTokens(start Start) int {
	return EstimateTokens(skillCatalogBlock(start.Skills))
}
