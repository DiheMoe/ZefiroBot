package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	unknownSkillText     = "没有这个技能，它可能已经被删除了。现在能用的技能看技能目录。"
	disabledSkillText    = "这个技能已经停用了，不要再用它。"
	unknownSkillFileText = "这个技能里没有这个文件，path 要写 SKILL.md 末尾的清单里的路径。"
	skillOffsetText      = "offset 要写 1 到 %d 之间的行号，这个文件有 %d 行。"
	// 每页留给开头和末尾说明的字数，不够时一页的末尾会被工具结果的上限截掉。
	pageNoteRunes = 100
)

// read_skill 的声明里不写有哪些技能，否则技能增删时工具列表也变了，它后面的提示缓存都要重写。
// 技能只有超级用户能写，所以它的结果不算不可信，读过以后照样能调用只给超级用户用的工具。
func (s *Service) readSkillTool() plugin.Tool {
	return plugin.Tool{
		Name:        rules.ReadSkillTool,
		Description: "读技能，也就是做某类事的方法。用户的请求和技能目录里的描述相符时，先读完 SKILL.md 再照着做，正文提到的附带文件有关时再读。",
		Params: []plugin.Param{
			{
				Name:        "name",
				Description: "技能名。",
				Type:        plugin.ParamString,
				Required:    true,
			},
			{
				Name:        "path",
				Description: "附带文件的路径，照抄 SKILL.md 末尾的清单，默认是 SKILL.md。",
				Type:        plugin.ParamString,
			},
			{
				Name:        "offset",
				Description: "从第几行接着读，照抄上一次结果末尾的行号，默认从头读。",
				Type:        plugin.ParamInteger,
			},
		},
		Permission: plugin.Everyone,
		Run:        s.readSkill,
	}
}

// 错误的说明里不回显模型写的名字和路径，理由和 rules.CheckArgs 一样。
func (s *Service) readSkill(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Name   string `json:"name"`
		Path   string `json:"path"`
		Offset int64  `json:"offset"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 read_skill 的参数：%w", err)
	}
	name := strings.TrimSpace(args.Name)
	found, err := s.d.Skills.Skill(ctx, name)
	switch {
	case errors.Is(err, port.ErrNotFound):
		return toolError(unknownSkillText), nil
	case err != nil:
		return plugin.ToolReply{}, err
	case !found.Enabled:
		return toolError(disabledSkillText), nil
	}
	title, text := "技能 "+name+" 的 "+skill.SkillMD, skillDocument(found)
	if path := strings.TrimSpace(args.Path); path != "" && path != skill.SkillMD {
		text, err = s.d.Skills.SkillFile(ctx, name, path)
		switch {
		case errors.Is(err, port.ErrNotFound):
			return toolError(unknownSkillFileText), nil
		case err != nil:
			return plugin.ToolReply{}, err
		}
		title = "技能 " + name + " 的文件 " + path
	}
	page, err := skill.PageOf(text, int(max(args.Offset, 1)), rules.ToolResultLimit-utf8.RuneCountInString(title)-pageNoteRunes)
	if errors.Is(err, skill.ErrLine) {
		return toolError(fmt.Sprintf(skillOffsetText, page.Total, page.Total)), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s，第 %d 到 %d 行，共 %d 行：\n\n%s", title, page.First, page.Last, page.Total, page.Text)
	if page.Last < page.Total {
		fmt.Fprintf(&b, "\n\n（后面还有 %d 行，用 offset %d 接着读）", page.Total-page.Last, page.Last+1)
	}
	return plugin.ToolReply{Text: b.String()}, nil
}

func skillDocument(s skill.Skill) string {
	body := strings.TrimRight(skill.Body(s.SkillMD), "\n")
	if len(s.Paths) == 0 {
		return body
	}
	list := "这个技能附带的文件，需要时用 read_skill 的 path 读：\n- " + strings.Join(s.Paths, "\n- ")
	if body == "" {
		return list
	}
	return body + "\n\n" + list
}

func (s *Service) enabledSkills(ctx context.Context) ([]skill.Summary, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return s.d.Skills.EnabledSkills(ctx)
}
