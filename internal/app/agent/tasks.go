package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	oneTaskPerTurnText = "这一轮已经发起过一个任务，一轮只能发起一个。等用户确认以后，下一轮再发起别的。"
	taskNumberParam    = "任务号。"
	commitsListed      = 10
	messageRunes       = 200
	answerRunes        = 500
	questionLines      = 4
	questionRunes      = 300
	overviewTasks      = 5
	linkExpiryLayout   = "2006-01-02 15:04"
)

var taskTextParam = fmt.Sprintf(`交给编码代理的任务原文，最长 %d 字，原样显示在确认卡片上。编码代理看不到聊天，你也没读过仓库，所以只写它从仓库里查不到的东西。
按需要写：目标；背景，即用户为什么要、已经知道和排除了什么；要分析时列出 3 到 7 个要逐条回答的问题；范围和限制；完成标准；不做的事。
最后写明交付什么：代码提交、网页、文件（例如程序、安装包和 PDF），还是只要报告。用户说部署时写交付网页。网页和文件由程序变成公开的链接，不要让编码代理去发布。
不要编造文件名和函数名，用户的猜测写成要核实的问题。`, taskrules.TextLimit)

// 任务的工具只看超级用户有没有对 Agent 说话，不看 call.Authority，否则群里有别人说话时，他自己也查不了、改不了任务。
// 代价是同一批里别人的话能引着模型查看或者取消任务，发起任务仍然要超级用户自己确认。
func (l *loop) taskTools() []plugin.Tool {
	return []plugin.Tool{
		{
			Name:        rules.StartTaskTool,
			Description: "把要写代码、运行程序或者读仓库才能做的工作交给沙箱里的编码代理，例如改代码、分析仓库、做网页、做程序、部署以前的任务做好的网页。一个任务可以同时交付几样东西。只在超级用户明确要求时调用，别人提出时告诉他要超级用户来说。只是写或者解释一段代码时直接回答。说不出用户最可能要的结果时先问他，说得出就直接发起，把你的理解写进任务原文。超级用户确认以后才开始。一个文件就写得完、不用共用数据的网页用 deploy_website。",
			Params: []plugin.Param{
				{Name: "text", Description: taskTextParam, Type: plugin.ParamString, Required: true},
				{Name: "target", Description: "目标仓库，已登记的写名字，用 task_status 查看，别的写 https:// 开头的地址。不涉及仓库或者写了 based_on 时不写。", Type: plugin.ParamString},
				{Name: "based_on", Description: "接着做哪个已经结束的任务。新任务沿用它的仓库，从它的提交开始，也能看到它的工作目录和最终回答，再次发布网页时链接不变。", Type: plugin.ParamInteger},
			},
			Permission: plugin.SuperUserOnly,
			Run:        l.asTaskSuperUser(l.startTask),
		},
		{
			Name:        rules.TaskStatusTool,
			Description: "查看一个任务的状态、进度、在等决定的问题、和编码代理来往的消息和费用。不写 task 时列出最近的任务、所有在等决定的任务、Runner 是否在线和已登记的仓库名。",
			Params:      []plugin.Param{{Name: "task", Description: taskNumberParam, Type: plugin.ParamInteger}},
			Permission:  plugin.SuperUserOnly,
			Run:         l.asTaskSuperUser(l.taskStatus),
		},
		{
			Name:        rules.TaskMessageTool,
			Description: "把超级用户这条消息的原文转发给一个排队或者运行中的任务的编码代理，用来问进度或者中途改要求，你不能改内容。编码代理的回答由程序直接发到聊天里。",
			Params: []plugin.Param{
				{Name: "task", Description: taskNumberParam, Type: plugin.ParamInteger, Required: true},
				{Name: "urgent", Description: "是否中断编码代理当前这一轮，默认等它做完手上这一步。", Type: plugin.ParamBoolean},
			},
			Permission: plugin.SuperUserOnly,
			Run:        l.asTaskSuperUser(l.taskMessage),
		},
		{
			Name:        rules.CancelTaskTool,
			Description: "取消一个待确认、排队或者运行中的任务。",
			Params:      []plugin.Param{{Name: "task", Description: taskNumberParam, Type: plugin.ParamInteger, Required: true}},
			Permission:  plugin.SuperUserOnly,
			Run:         l.asTaskSuperUser(l.cancelTask),
		},
		{
			Name:        rules.ReadTaskResultTool,
			Description: "分页读一个已经结束的任务的最终回答或者分析报告，每页约 4000 字。超级用户的要求用得到内容时才读。",
			Params: []plugin.Param{
				{Name: "task", Description: taskNumberParam, Type: plugin.ParamInteger, Required: true},
				{Name: "page", Description: "第几页，默认 1。", Type: plugin.ParamInteger},
			},
			Permission: plugin.SuperUserOnly,
			Run:        l.asTaskSuperUser(l.readTaskResult),
		},
		{
			Name:        rules.AnswerTaskQuestionTool,
			Description: "把超级用户的决定交给在等回答的编码代理。只在他做了决定时调用，不要替他决定。",
			Params: []plugin.Param{
				{Name: "task", Description: taskNumberParam, Type: plugin.ParamInteger, Required: true},
				{Name: "answer", Description: "选了什么、编码代理接下来怎么做。", Type: plugin.ParamString, Required: true},
			},
			Permission: plugin.SuperUserOnly,
			Run:        l.asTaskSuperUser(l.answerTaskQuestion),
		},
	}
}

func (l *loop) asTaskSuperUser(f func(context.Context, plugin.ToolCall, *task.SuperUser) (plugin.ToolReply, error)) func(context.Context, plugin.ToolCall) (plugin.ToolReply, error) {
	return func(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
		su, err := l.s.d.Tasks.SuperUser(l.s.actor(l.taskRequest()))
		if err != nil {
			return plugin.ToolReply{}, err
		}
		return f(ctx, call, su)
	}
}

const noSuperUserAuthorityText = "这一批里对你说话的人或者群聊记录里说话的人有不是超级用户的，有消息引用了不知道是谁写的消息，或者这一轮用过的工具返回了别人写的内容，例如网页、任务的进度和结果、MCP 服务器或者插件的结果，所以这个工具没有执行。请超级用户下一轮不引用消息，单独再发一次这个要求，那时先调用这个工具，再调用会返回别人写的内容的工具。群里有别人在聊天时，请超级用户改用命令，或者去私聊里说。"

// 一轮只发一张确认卡片，超级用户一次只用看完一份原文，决定一个任务。
func (t *turn) reserveCard() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cardReserved {
		return false
	}
	t.cardReserved = true
	return true
}

func (t *turn) setCard(card *taskrules.Task) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.card, t.cardReserved = card, card != nil
}

func (t *turn) pendingCard() *taskrules.Task {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.card
}

func (l *loop) startTask(ctx context.Context, call plugin.ToolCall, su *task.SuperUser) (plugin.ToolReply, error) {
	var args struct {
		Text    string `json:"text"`
		Target  string `json:"target"`
		BasedOn int64  `json:"based_on"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 start_task 的参数：%w", err)
	}
	if !l.reserveCard() {
		return toolError(oneTaskPerTurnText), nil
	}
	started, err := su.Start(ctx, task.StartRequest{
		Workspace: call.Workspace,
		Text:      args.Text,
		Target:    args.Target,
		BasedOn:   args.BasedOn,
	})
	if err != nil {
		l.setCard(nil)
		return taskRefusal(err)
	}
	l.setCard(&started.Task)
	id := started.Task.ID
	// 这一轮被打断以后，接手的实例靠它补发卡片，也靠它不让模型再发起一个任务。
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := l.s.d.Conversation.SetTurnTask(writeCtx, l.workspace, l.token, l.turnSeq, id); err != nil {
		l.s.warn(ctx, l.workspace, "记下这一轮发起的任务失败", err)
	}
	text := fmt.Sprintf("任务 %d 建好了，现在是待确认，还没有开始。程序会在你的回答前面发出写着任务原文的确认卡片，并在你的回答下面挂上确认和取消按钮。所以回答里不要复述卡片的内容，也不要讲怎么确认，只用一两句话说明你对这个任务的理解，或者用户需要知道的提醒。不要说任务已经开始。", id)
	if !started.RunnerOnline {
		text += "现在没有在线的 Runner，确认以后要等 Runner 上线才会开始，这一点也要告诉用户。"
	}
	return plugin.ToolReply{Text: text}, nil
}

func (l *loop) taskStatus(ctx context.Context, call plugin.ToolCall, su *task.SuperUser) (plugin.ToolReply, error) {
	var args struct {
		Task *int64 `json:"task"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 task_status 的参数：%w", err)
	}
	if args.Task == nil {
		overview, err := su.Overview(ctx, 0, overviewTasks)
		if err != nil {
			return taskRefusal(err)
		}
		return plugin.ToolReply{Text: overviewText(overview, time.Now())}, nil
	}
	d, err := su.Detail(ctx, *args.Task)
	if err != nil {
		return taskRefusal(err)
	}
	return plugin.ToolReply{Text: statusText(d.Task, d.Messages, d.Question, time.Now())}, nil
}

// 带给编码代理的是超级用户的原文，不是模型写的参数，所以网页里的指令借不了这条路对编码代理说话。
func (l *loop) taskMessage(ctx context.Context, call plugin.ToolCall, su *task.SuperUser) (plugin.ToolReply, error) {
	var args struct {
		Task   int64 `json:"task"`
		Urgent bool  `json:"urgent"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 task_message 的参数：%w", err)
	}
	asked := l.taskRequest()
	_, err := su.Relay(ctx, task.RelayRequest{
		TaskID:    args.Task,
		Workspace: call.Workspace,
		ReplyTo:   asked.ReplyTo,
		Text:      asked.Text,
		Urgent:    args.Urgent,
		At:        asked.At,
	})
	if err != nil {
		return taskRefusal(err)
	}
	text := fmt.Sprintf("已经把用户这条消息的原文记下，会转发给任务 %d 的编码代理。", args.Task)
	if args.Urgent {
		text += "它会中断手上的这一轮来看。"
	} else {
		text += "它做完手上这一步就会看到。"
	}
	return plugin.ToolReply{Text: text + "它的回答由程序直接发到聊天里，你不用转述，也不要猜它会怎么回答。"}, nil
}

func (l *loop) answerTaskQuestion(ctx context.Context, call plugin.ToolCall, su *task.SuperUser) (plugin.ToolReply, error) {
	var args struct {
		Task   int64  `json:"task"`
		Answer string `json:"answer"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 answer_task_question 的参数：%w", err)
	}
	if err := su.AnswerQuestion(ctx, task.AnswerRequest{TaskID: args.Task, Text: args.Answer, Workspace: call.Workspace}); err != nil {
		return taskRefusal(err)
	}
	return plugin.ToolReply{Text: fmt.Sprintf("已经把超级用户的决定交给任务 %d 的编码代理，它拿到以后接着干。", args.Task)}, nil
}

func (l *loop) cancelTask(ctx context.Context, call plugin.ToolCall, su *task.SuperUser) (plugin.ToolReply, error) {
	var args struct {
		Task int64 `json:"task"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 cancel_task 的参数：%w", err)
	}
	t, err := su.Cancel(ctx, args.Task)
	switch {
	case errors.Is(err, taskrules.ErrNotActive):
		return toolError(fmt.Sprintf("任务 %d 的状态为“%s”，无法取消。", t.ID, t.Status.Label())), nil
	case err != nil:
		return taskRefusal(err)
	case t.Status == taskrules.Canceled:
		return plugin.ToolReply{Text: fmt.Sprintf("任务 %d 已取消。", t.ID)}, nil
	}
	return plugin.ToolReply{Text: fmt.Sprintf("已经请求取消任务 %d。编码代理停下以后，程序会给超级用户发通知。", t.ID)}, nil
}

func (l *loop) readTaskResult(ctx context.Context, call plugin.ToolCall, su *task.SuperUser) (plugin.ToolReply, error) {
	var args struct {
		Task int64 `json:"task"`
		Page *int  `json:"page"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 read_task_result 的参数：%w", err)
	}
	t, err := su.Task(ctx, args.Task)
	if err != nil {
		return taskRefusal(err)
	}
	report := strings.TrimSpace(t.Result.Report)
	switch {
	case !t.Status.Terminal():
		return toolError(fmt.Sprintf("任务 %d 尚未结束，状态为“%s”。进度用 task_status 查看。", t.ID, t.Status.Label())), nil
	case report == "":
		return toolError(fmt.Sprintf("任务 %d 没有最终回答，状态为“%s”。", t.ID, t.Status.Label())), nil
	}
	number := 1
	if args.Page != nil {
		number = *args.Page
	}
	part, pages, ok := rules.PageOf(report, number, pageRunes)
	if !ok {
		return toolError(fmt.Sprintf("这个任务的最终回答只有 %d 页。", pages)), nil
	}
	text := fmt.Sprintf("任务 %d 的最终回答，第 %d/%d 页，共约 %d 字\n\n%s", t.ID, number, pages, utf8.RuneCountInString(report), part)
	if number < pages {
		text += fmt.Sprintf("\n\n（还有下一页，把 page 设为 %d 继续读）", number+1)
	}
	return plugin.ToolReply{Text: text}, nil
}

func taskRefusal(err error) (plugin.ToolReply, error) {
	if _, ok := refusal.KindOf(err); !ok {
		return plugin.ToolReply{}, err
	}
	return toolError(err.Error() + "。" + taskAdvice(err)), nil
}

func taskAdvice(err error) string {
	switch {
	case errors.Is(err, task.ErrNoTask):
		return "任务号用 task_status 查看。"
	case errors.Is(err, taskrules.ErrHiddenText):
		return "去掉它们再发起。"
	case errors.Is(err, taskrules.ErrTarget):
		return "已登记的仓库名用 task_status 查看，地址不能带用户名、端口和参数。"
	case errors.Is(err, task.ErrTargetMismatch):
		return "不要再写 target。"
	case errors.Is(err, taskrules.ErrNotActive):
		return "无法转发消息。"
	case errors.Is(err, task.ErrAlreadyRelayed):
		return "不用再转发。"
	case errors.Is(err, taskrules.ErrNotRunning):
		return "回答交不过去了。"
	case errors.Is(err, taskrules.ErrNoQuestion):
		return "可能已经有人回答过了。"
	case errors.Is(err, task.ErrEmptyRelay):
		return "用户这条消息没有文字。"
	case errors.Is(err, taskrules.ErrMessageTooLong):
		return "回答太长时精简以后再交。"
	}
	return ""
}

func (s *Service) taskUpdates(ctx context.Context, workspace plugin.Workspace, speakers []plugin.Actor, since time.Time) ([]string, error) {
	if s.d.Tasks == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	u, err := s.d.Tasks.Updates(ctx, workspace, speakers, since)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, t := range u.Finished {
		line := fmt.Sprintf("任务 %d 已经结束，状态：%s", t.ID, t.Status.Label())
		if t.ReportRunes > 0 {
			line += fmt.Sprintf("，最终回答共约 %d 字", t.ReportRunes)
		}
		if t.WebsiteURL != "" {
			line += "，网页：" + t.WebsiteURL
		}
		if t.Files > 0 {
			line += fmt.Sprintf("，交付了 %d 个文件，链接用 task_status 查", t.Files)
		}
		lines = append(lines, line)
	}
	for _, t := range u.Waiting {
		lines = append(lines, fmt.Sprintf("任务 %d 在等超级用户决定", t.ID))
	}
	return lines, nil
}

func runnerText(o task.Overview) string {
	text := "现在没有在线的 Runner，确认过的任务要等它上线才会开始。"
	if o.RunnerOnline {
		text = "Runner 在线。"
	}
	if len(o.Repos) == 0 {
		return text + "\n没有已登记的仓库。"
	}
	return text + "\n已登记的仓库：" + strings.Join(o.Repos, "、") + "。"
}

func overviewText(o task.Overview, now time.Time) string {
	var b strings.Builder
	b.WriteString(runnerText(o))
	if len(o.Tasks) == 0 {
		b.WriteString("\n还没有任务。")
		return b.String()
	}
	b.WriteString("\n最近的任务：")
	for _, t := range o.Tasks {
		writeOverviewTask(&b, t, o.Questions, now)
	}
	if len(o.Waiting) > 0 {
		b.WriteString("\n更早的、在等你决定的任务：")
		for _, t := range o.Waiting {
			writeOverviewTask(&b, t, o.Questions, now)
		}
	}
	return b.String()
}

func writeOverviewTask(b *strings.Builder, t taskrules.Task, questions map[int64]taskrules.Question, now time.Time) {
	status := t.Status.Label()
	q, waiting := questions[t.ID]
	if waiting {
		status = waitingLabel
	}
	fmt.Fprintf(b, "\n任务 %d｜%s｜%s｜%s前发起", t.ID, t.TargetLabel(), status, taskrules.FormatDuration(now.Sub(t.CreatedAt)))
	if waiting {
		b.WriteString("\n  编码代理的问题，开头是：\n  " + strings.ReplaceAll(questionPreview(q.Text), "\n", "\n  "))
	}
}

const waitingLabel = "等你决定"

func questionPreview(text string) string {
	var lines []string
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" && len(lines) < questionLines {
			lines = append(lines, line)
		}
	}
	return truncate.RunesEllipsis(strings.Join(lines, "\n"), questionRunes)
}

var todoLabels = map[taskrules.TodoState]string{
	taskrules.TodoPending:    "待办",
	taskrules.TodoInProgress: "进行中",
	taskrules.TodoCompleted:  "完成",
}

func statusText(t taskrules.Task, messages []taskrules.Message, question taskrules.Question, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "任务 %d｜目标：%s｜%s\n状态：%s", t.ID, t.TargetLabel(), t.StartLabel(), t.Status.Label())
	switch {
	case t.Status == taskrules.Running:
		fmt.Fprintf(&b, "，已经跑了 %s", taskrules.FormatDuration(t.Elapsed(now)))
		if !t.Progress.At.IsZero() {
			fmt.Fprintf(&b, "，%s前报过进度", taskrules.FormatDuration(now.Sub(t.Progress.At)))
		}
		if t.CancelRequested {
			b.WriteString("\n已经请求取消，在等编码代理停下")
		}
		if question.ID != 0 {
			fmt.Fprintf(&b, "\n%s：编码代理 %s前提了问题，在等回答。问题是它写的：\n%s", waitingLabel, taskrules.FormatDuration(now.Sub(question.AskedAt)), question.Text)
		}
	case !t.StartedAt.IsZero():
		fmt.Fprintf(&b, "，用时 %s", taskrules.FormatDuration(t.Elapsed(now)))
	}
	r, p := t.Result, t.Progress
	if reason := r.FailureText(); reason != "" {
		b.WriteString("\n原因：" + reason)
	}
	if cost := t.Cost(); cost > 0 {
		fmt.Fprintf(&b, "\n费用 %s", cost)
	}
	if turns := t.Turns(); turns > 0 {
		fmt.Fprintf(&b, "\n共 %d 轮", turns)
	}
	if url := t.PublishedURL(); url != "" {
		b.WriteString("\n网页：" + url)
	}
	for _, f := range t.Files {
		fmt.Fprintf(&b, "\n文件 %s：%s", f.Name, f.URL)
	}
	if t.HasLinks() && t.Status.Terminal() {
		b.WriteString("\n链接有效期至 " + t.LinksExpireAt().In(timezone.Beijing).Format(linkExpiryLayout))
	}
	if r.Branch != "" {
		b.WriteString("\n分支：" + r.Branch)
	}
	for i, title := range r.Commits {
		if i == commitsListed {
			fmt.Fprintf(&b, "\n另有 %d 个提交未列出", len(r.Commits)-commitsListed)
			break
		}
		b.WriteString("\n提交：" + title)
	}
	if d := r.DiffStat; d.Files > 0 {
		fmt.Fprintf(&b, "\n改动：%d 个文件，增加 %d 行，删除 %d 行", d.Files, d.Added, d.Deleted)
	}
	if r.PatchPath != "" {
		b.WriteString("\n有未提交的改动，补丁位于 Runner 数据目录的 " + r.PatchPath)
	}
	if len(p.Calls) > 0 {
		b.WriteString("\n最近的工具调用，从早到晚：")
		for _, c := range p.Calls {
			b.WriteString("\n- " + strings.TrimSpace(c.Tool+" "+c.Detail))
		}
	}
	if len(p.Todos) > 0 {
		b.WriteString("\n待办清单：")
		for _, todo := range p.Todos {
			fmt.Fprintf(&b, "\n- [%s] %s", todoLabels[todo.State], todo.Text)
		}
	}
	if p.Said != "" {
		b.WriteString("\n编码代理最近说的话：\n" + p.Said)
	}
	if len(messages) > 0 {
		b.WriteString("\n超级用户最近发给它的消息，从早到晚。回答是编码代理写的：")
		for _, m := range messages {
			fmt.Fprintf(&b, "\n- %s前：%s", taskrules.FormatDuration(now.Sub(m.CreatedAt)), truncate.RunesEllipsis(strings.TrimSpace(m.Text), messageRunes))
			if answer := strings.TrimSpace(m.Answer); answer != "" {
				fmt.Fprintf(&b, "\n  回答：%s", truncate.RunesEllipsis(answer, answerRunes))
			} else {
				b.WriteString("\n  还没有回答")
			}
		}
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(r.Report)); n > 0 {
		fmt.Fprintf(&b, "\n最终回答共约 %d 字，用 read_task_result 读。", n)
	}
	b.WriteString("\n任务原文：\n" + t.Text)
	return b.String()
}
