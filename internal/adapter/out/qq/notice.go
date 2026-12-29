package qq

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	renderrules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/markdown"
	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
)

const (
	reportPreviewRunes    = 500
	taskMessageQuoteRunes = 30
	commitsShown          = 5
	// 比上限少的这 100 字没有记下理由，改成和上限一样以前要先实测。
	oneMessageLimit = qqmessage.MessageLimit - 100
)

func cardText(t taskrules.Task) string {
	return fmt.Sprintf("任务 %d 等待确认\n目标：%s\n%s\n原文：\n%s", t.ID, t.TargetLabel(), t.StartLabel(), t.Text)
}

// 任务原文要放在代码块里照原样画出来，因为排版过的 Markdown 会藏起其中一部分，例如链接的地址。
// 超级用户确认的必须正是编码代理收到的原文。
func cardDocument(t taskrules.Task) renderrules.Document {
	return renderrules.Document{
		Title:    fmt.Sprintf("任务 %d 等待确认", t.ID),
		Subtitle: "目标：" + t.TargetLabel() + "，" + t.StartLabel(),
		Body:     markdown.CodeBlock(t.Text),
	}
}

func usageText(t taskrules.Task, now time.Time) string {
	if t.StartedAt.IsZero() {
		return ""
	}
	parts := []string{"用时 " + taskrules.FormatDuration(t.Elapsed(now))}
	if cost := t.Cost(); cost > 0 {
		parts = append(parts, "费用 "+cost.String())
	}
	return strings.Join(append(parts, fmt.Sprintf("共 %d 轮", t.Turns())), "，")
}

func linkLines(t taskrules.Task) []string {
	if !t.HasLinks() {
		return nil
	}
	var lines []string
	if url := t.PublishedURL(); url != "" {
		lines = append(lines, "网页："+url)
	}
	for _, f := range t.Files {
		lines = append(lines, f.Name+"："+f.URL)
	}
	return append(lines, "有效期至 "+t.LinksExpireAt().In(timezone.Beijing).Format("1 月 2 日 15:04"))
}

func outcomeLines(t taskrules.Task) []string {
	r := t.Result
	lines := linkLines(t)
	if r.Branch != "" {
		lines = append(lines, "分支："+r.Branch)
	}
	for i, title := range r.Commits {
		if i == commitsShown {
			lines = append(lines, fmt.Sprintf("另有 %d 个提交未列出", len(r.Commits)-commitsShown))
			break
		}
		lines = append(lines, "提交："+title)
	}
	if d := r.DiffStat; d.Files > 0 {
		lines = append(lines, fmt.Sprintf("改动：%d 个文件，增加 %d 行，删除 %d 行", d.Files, d.Added, d.Deleted))
	}
	if r.PatchPath != "" {
		lines = append(lines, "有未提交的改动，补丁位于 Runner 数据目录的 "+r.PatchPath)
	} else if t.Status == taskrules.Canceled {
		lines = append(lines, "没有未提交的改动")
	}
	return lines
}

// 图片里的链接点不了，所以交付了网页或者文件的任务只发文字，别的内容留给命令去看。
func linksText(t taskrules.Task) string {
	lines := []string{fmt.Sprintf("任务 %d %s", t.ID, t.Status.Label())}
	if reason := t.Result.FailureText(); reason != "" {
		lines = append(lines, "原因："+reason)
	}
	lines = append(append(lines, linkLines(t)...), fmt.Sprintf(moreResultText, t.ID))
	return truncate.RunesEllipsis(strings.Join(lines, "\n"), oneMessageLimit)
}

func finishedText(t taskrules.Task, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "任务 %d（%s）%s", t.ID, t.TargetLabel(), t.Status.Label())
	if reason := t.Result.FailureText(); reason != "" {
		b.WriteString("\n原因：" + reason)
	}
	if usage := usageText(t, now); usage != "" {
		b.WriteString("\n" + usage)
	}
	for _, line := range outcomeLines(t) {
		b.WriteString("\n" + line)
	}
	if report := strings.TrimSpace(t.Result.Report); report != "" {
		b.WriteString("\n\n最终回答（节选）：\n" + truncate.RunesEllipsis(report, reportPreviewRunes))
		fmt.Fprintf(&b, "\n\n"+moreResultText+"。", t.ID)
	}
	return truncate.RunesEllipsis(b.String(), oneMessageLimit)
}

func finishedDocument(t taskrules.Task, now time.Time) renderrules.Document {
	title := fmt.Sprintf("任务 %d %s", t.ID, t.Status.Label())
	if t.Status == taskrules.Succeeded {
		title = fmt.Sprintf("任务 %d 已完成", t.ID)
	}
	var body strings.Builder
	if reason := t.Result.FailureText(); reason != "" {
		body.WriteString("- 原因：" + reason + "\n")
	}
	for _, line := range outcomeLines(t) {
		body.WriteString("- " + line + "\n")
	}
	switch report := strings.TrimSpace(t.Result.Report); {
	case report != "" && body.Len() > 0:
		body.WriteString("\n---\n\n" + report)
	case report != "":
		body.WriteString(report)
	case body.Len() == 0:
		body.WriteString("没有最终回答。")
	}
	return renderrules.Document{
		Title:    title,
		Badge:    t.Status.Label(),
		Subtitle: "目标：" + t.TargetLabel(),
		Footer:   usageText(t, now),
		Body:     body.String(),
	}
}

// 扫二维码打开的网页上只有标题和正文，所以副标题和页脚排在正文前面。
// doc.Body 要是还没有截短的全文。
func originalOf(doc renderrules.Document) string {
	parts := []string{doc.Subtitle}
	if doc.Footer != "" {
		parts = append(parts, doc.Footer)
	}
	return strings.Join(append(parts, doc.Body), "\n\n")
}

func answerHeading(m taskrules.Message) string {
	return fmt.Sprintf("任务 %d 的编码代理回答了你的消息", m.TaskID)
}

// 私聊里的回答发给每个超级用户，不一定是带话的人，带了好几句话时也要分得清，所以引用带的话的开头。
func lateAnswerHeading(m taskrules.Message) string {
	return fmt.Sprintf("任务 %d 的编码代理回答了消息“%s”", m.TaskID, truncate.RunesEllipsis(strings.Join(strings.Fields(m.Text), " "), taskMessageQuoteRunes))
}

func answerText(heading string, m taskrules.Message) string {
	return truncate.RunesEllipsis(heading+"：\n"+strings.TrimSpace(m.Answer), oneMessageLimit)
}

const howToDecideText = "请在私聊中直接回复你的决定。"

func askedHeading(q taskrules.Question) string {
	return fmt.Sprintf("任务 %d 的编码代理等待你的决定", q.TaskID)
}

func askedDocument(q taskrules.Question) renderrules.Document {
	return renderrules.Document{Title: askedHeading(q), Body: strings.TrimSpace(q.Text), Footer: howToDecideText}
}

func askedText(q taskrules.Question) string {
	head, tail := askedHeading(q)+"：\n", "\n"+howToDecideText
	room := oneMessageLimit - utf8.RuneCountInString(head) - utf8.RuneCountInString(tail)
	return head + truncate.RunesEllipsis(strings.TrimSpace(q.Text), room) + tail
}
