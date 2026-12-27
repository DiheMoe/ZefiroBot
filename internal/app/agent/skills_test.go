package agent

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
)

type storedSkill struct {
	skill.Skill
	files []skill.File
}

func (m *fakeStore) EnabledSkills(context.Context) ([]skill.Summary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var enabled []skill.Summary
	for _, s := range m.skills {
		if s.Enabled {
			enabled = append(enabled, s.Summary())
		}
	}
	slices.SortFunc(enabled, func(a, b skill.Summary) int { return strings.Compare(a.Name, b.Name) })
	return enabled, nil
}

func (m *fakeStore) Skill(_ context.Context, name string) (skill.Skill, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.skills[name]
	if !ok {
		return skill.Skill{}, port.ErrNotFound
	}
	return s.Skill, nil
}

func (m *fakeStore) SkillFile(_ context.Context, name, path string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.skills[name].files {
		if f.Path == path {
			return f.Content, nil
		}
	}
	return "", port.ErrNotFound
}

func putSkill(t *testing.T, m *fakeStore, name, description, body string, enabled bool, files ...skill.File) {
	t.Helper()
	v, err := skill.NewVersion("---\nname: "+name+"\ndescription: "+description+"\n---\n\n"+body, files)
	if err != nil {
		t.Fatal(err)
	}
	s := skill.Skill{Name: v.Name, Description: v.Description, SkillMD: v.SkillMD, Hash: v.Hash, Enabled: enabled}
	for _, f := range v.Files {
		s.Paths = append(s.Paths, f.Path)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.skills[name] = storedSkill{Skill: s, files: v.Files}
}

func dropSkill(m *fakeStore, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.skills, name)
}

func TestAfterASkillChangesTheNextTurnSeesTheNewCatalogAndNoOldBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		llm := &fakeLLM{respond: func(_ int, req port.LLMRequest) (port.LLMResponse, error) {
			if lastResults(req) == nil && strings.HasSuffix(lastUser(req), "帮我填表") {
				return calls(use("c1", rules.ReadSkillTool, `{"name":"pdf-forms"}`)), nil
			}
			return answer("好的", 100), nil
		}}
		s := newService(m, llm)
		oldBody := "旧版：姓名写在第一栏。"
		putSkill(t, m, "pdf-forms", "填 PDF 表单", oldBody, true)
		putSkill(t, m, "old-notes", "旧的笔记", "不用了。", true)

		talk(t, s, member, group, "帮我填表")
		putSkill(t, m, "pdf-forms", "填 PDF 表单和签名", "新版：姓名写在第二栏。", true)
		putSkill(t, m, "slides", "做幻灯片", "一页一个要点。", true)
		dropSkill(m, "old-notes")
		talk(t, s, member, group, "谢谢")
		talk(t, s, member, group, "再见")

		reqs := requests(llm)
		if before := allText(reqs[1]); !strings.Contains(before, oldBody) {
			t.Fatalf("the turn that read the skill does not hold its body:\n%s", before)
		}
		after := allText(reqs[2])
		catalog := "[技能目录，需要时用 read_skill 读技能的正文]\n- pdf-forms：填 PDF 表单和签名\n- slides：做幻灯片"
		if opening := reqs[2].Messages[0].User[0].Text; opening != catalog || strings.Contains(after, "旧版") || !strings.Contains(after, "帮我填表") {
			t.Fatalf("the turn after the change = %q, want it to open with %q and keep the conversation without the old body", after, catalog)
		}
		if !reflect.DeepEqual(reqs[3].Messages[:len(reqs[2].Messages)], reqs[2].Messages) {
			t.Fatal("the turn after that does not start with the same messages, so nothing is read from the cache")
		}
	})
}

func allText(req port.LLMRequest) string {
	var b strings.Builder
	for _, msg := range req.Messages {
		for _, p := range msg.User {
			b.WriteString(p.Text + "\n")
		}
		for _, r := range msg.Results {
			b.WriteString(r.Text + "\n")
		}
		if msg.Reply != nil {
			b.WriteString(msg.Reply.Text + "\n")
		}
	}
	return b.String()
}

func TestADisabledOrDeletedSkillCannotBeRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		llm := &fakeLLM{respond: func(_ int, req port.LLMRequest) (port.LLMResponse, error) {
			if lastResults(req) != nil {
				return answer("好的", 100), nil
			}
			return calls(use("c1", rules.ReadSkillTool, `{"name":"pdf-forms"}`), use("c2", rules.ReadSkillTool, `{"name":"pdf-forms","path":"references/fields.md"}`)), nil
		}}
		s := newService(m, llm)
		putSkill(t, m, "pdf-forms", "填 PDF 表单", "先读字段说明。", true, skill.File{Path: "references/fields.md", Content: "姓名写全名。"})
		read := func(text string) []rules.ToolResult {
			t.Helper()
			talk(t, s, member, group, text)
			reqs := requests(llm)
			return lastResults(reqs[len(reqs)-1])
		}

		results := read("填表")
		if results[0].Error || !strings.Contains(results[0].Text, "先读字段说明。") || !strings.Contains(results[0].Text, "- references/fields.md") ||
			results[1].Error || !strings.Contains(results[1].Text, "姓名写全名。") {
			t.Fatalf("reading an enabled skill = %+v", results)
		}
		putSkill(t, m, "pdf-forms", "填 PDF 表单", "先读字段说明。", false, skill.File{Path: "references/fields.md", Content: "姓名写全名。"})
		for _, r := range read("再填一次") {
			if !r.Error || r.Text != disabledSkillText {
				t.Fatalf("reading a disabled skill = %+v, want %q", r, disabledSkillText)
			}
		}
		dropSkill(m, "pdf-forms")
		for _, r := range read("还能填吗") {
			if !r.Error || r.Text != unknownSkillText {
				t.Fatalf("reading a deleted skill = %+v, want %q", r, unknownSkillText)
			}
		}
	})
}

var nextOffset = regexp.MustCompile(`用 offset (\d+) 接着读）$`)

func TestReadSkillPagesEndOnWholeLinesAndReadingOnFromEachOffsetGetsTheWholeFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var lines []string
		for i := range 100 {
			head := fmt.Sprintf("第 %d 行 ", i+1)
			lines = append(lines, head+strings.Repeat("长", 399-utf8.RuneCountInString(head)))
		}
		content := strings.Join(lines, "\n")
		m := newFakeStore()
		llm := &fakeLLM{respond: func(_ int, req port.LLMRequest) (port.LLMResponse, error) {
			args := `{"name":"pdf-forms","path":"references/long.md"}`
			if results := lastResults(req); results != nil {
				m := nextOffset.FindStringSubmatch(results[0].Text)
				if m == nil {
					return answer("读完了", 100), nil
				}
				args = `{"name":"pdf-forms","path":"references/long.md","offset":` + m[1] + `}`
			}
			return calls(use("c", rules.ReadSkillTool, args)), nil
		}}
		s := newService(m, llm)
		putSkill(t, m, "pdf-forms", "填 PDF 表单", "先读 references/long.md。", true, skill.File{Path: "references/long.md", Content: content})
		talk(t, s, member, group, "帮我填表")

		var read []string
		for _, req := range requests(llm) {
			results := lastResults(req)
			if results == nil {
				continue
			}
			text := results[0].Text
			if results[0].Error || utf8.RuneCountInString(text) > rules.ToolResultLimit || strings.Contains(text, "（结果太长") {
				t.Fatalf("a page of %d characters is an error or was clipped, error=%v", utf8.RuneCountInString(text), results[0].Error)
			}
			_, body, _ := strings.Cut(text, "：\n\n")
			if i := strings.LastIndex(body, "\n\n（后面还有"); i >= 0 {
				body = body[:i]
			}
			got := strings.Split(body, "\n")
			if want := lines[len(read) : len(read)+len(got)]; !reflect.DeepEqual(got, want) {
				t.Fatalf("the page after line %d does not hold whole lines", len(read))
			}
			read = append(read, got...)
		}
		if strings.Join(read, "\n") != content {
			t.Fatalf("read %d of %d lines, want the whole file", len(read), len(lines))
		}
	})
}
