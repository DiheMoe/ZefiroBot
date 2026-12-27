package qa

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/linebreak"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

//go:embed help.md
var help string

const (
	separator       = "你答"
	questionLimit   = 50
	answerLimit     = 500
	imageBytesLimit = 2 << 20
	listLimit       = 1500
	confirmWord     = "确定"
	askMemberText   = "请 @ 要删除问题的人~"
	askQuestionText = "请发送要删除的问题~"
	notFoundText    = "我不记得“%s”这个问题"
	noPairsText     = "本群没有设置任何问答"
)

var (
	errTooManyPairs      = errors.New("问答的条数到了上限")
	errTooManyImageBytes = errors.New("问答的图片加起来超过了上限")
)

type Pair struct {
	Question string
	Answer   string
	Images   []plugin.Image
}

// 已经有的同一个问题会被替换，所以不算在 Usage 里。
// Pairs 只数 owner 在 workspace 里的问答。
// ImageBytes 在 owner 不为空时算 owner 在所有工作区里的问答的图片，因为每个私聊都是一个工作区，owner 为空时只算 workspace 的“有人问”的图片。
type Usage struct {
	Pairs      int
	ImageBytes int
}

// owner 为空的问答是“有人问”，对整个群有效，否则只对 owner 自己有效。
// 问题按 Key 比较，所以只是大小写不同的问题是同一个。
type Pairs interface {
	// Set 在同一个事务里调用 admit 和存下 p，已经有同一个问题时替换它的原文、回答和图片。
	// admit 返回错误时什么都不存，错误原样返回。
	// 几次 Set 必须排着队进行，否则同时设的问答会一起超出上限。
	Set(ctx context.Context, workspace plugin.Workspace, owner string, p Pair, admit func(Usage) error) error
	// asker 自己的问答优先于“有人问”。
	Find(ctx context.Context, workspace plugin.Workspace, asker, question string) (p Pair, ok bool, err error)
	Has(ctx context.Context, workspace plugin.Workspace, owner, question string) (bool, error)
	Delete(ctx context.Context, workspace plugin.Workspace, owner, question string) (deleted bool, err error)
	Questions(ctx context.Context, workspace plugin.Workspace, owner string) ([]string, error)
	// Count 和 DeleteAll 包括 workspace 里每个人自己的问答。
	Count(ctx context.Context, workspace plugin.Workspace) (int, error)
	DeleteAll(ctx context.Context, workspace plugin.Workspace) (deleted int, err error)
}

func Key(question string) string { return strings.ToLower(question) }

func New(pairs Pairs) plugin.Plugin {
	s := &service{pairs: pairs}
	isPair := plugin.RecognizableArgs(func(_ context.Context, call plugin.Call) (bool, error) {
		_, ok := parsePair(call.Args, len(call.Images), true)
		return ok, nil
	})
	return plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               "qa",
			Name:             "问答",
			Summary:          "自定义问答，收到与问题完全相同的消息时自动回答，回答可以包含图片",
			Help:             help,
			Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{
			{Names: []string{"我问"}, Permission: plugin.Everyone, Kind: isPair, Run: s.setPersonal},
			{
				Names:      []string{"有人问", "大家问"},
				Workspaces: []plugin.WorkspaceKind{plugin.Group},
				Permission: plugin.WorkspaceAdmin,
				Kind:       isPair,
				Run:        s.setGroup,
			},
			{Names: []string{"不要回答", "不再回答"}, Permission: plugin.Everyone, Kind: plugin.RecognizableArgs(s.isOwnQuestion), Run: s.deletePersonal},
			{
				Names:      []string{"删除有人问", "删除大家问"},
				Workspaces: []plugin.WorkspaceKind{plugin.Group},
				Permission: plugin.WorkspaceAdmin,
				Kind:       plugin.RecognizableArgs(s.isGroupQuestion),
				Run:        s.deleteGroup,
			},
			{
				Names:      []string{"删除我问"},
				Workspaces: []plugin.WorkspaceKind{plugin.Group},
				Permission: plugin.WorkspaceAdmin,
				Dialog:     plugin.NewDialog("delete-member", 1, s.askQuestion, s.takeQuestion, s.takeMember),
			},
			{Names: []string{"看看我问", "查看我问"}, Permission: plugin.Everyone, Kind: plugin.NoArgs, Run: s.listPersonal},
			{
				Names:      []string{"看看有人问", "看看大家问", "查看有人问"},
				Workspaces: []plugin.WorkspaceKind{plugin.Group},
				Permission: plugin.Everyone,
				Kind:       plugin.NoArgs,
				Run:        s.listGroup,
			},
			{
				Names:      []string{"删除所有问答", "delallqa"},
				Workspaces: []plugin.WorkspaceKind{plugin.Group},
				Permission: plugin.WorkspaceAdmin,
				Kind:       plugin.NoArgs,
				Dialog:     plugin.NewDialog("delete-all", 1, s.confirmDeleteAll, s.deleteAll),
			},
		},
		Match: s.answer,
	}
}

type service struct {
	pairs Pairs
}

// “你答”后面接着这些字时，多半是“你答应”“你答案”这样的词。
const wordsAfterSeparator = "应案复对错题"

// 命令名后面不加空格时 strict 要为 true，否则“我问他你答应了没”这样的聊天会被当成设问答。
// 消息里的图片都算回答的，因为平台不告诉图片在文字里的位置。
func parsePair(args string, images int, strict bool) (Pair, bool) {
	from := 0
	for {
		i := strings.Index(args[from:], separator)
		if i < 0 {
			return Pair{}, false
		}
		i += from
		from = i + len(separator)
		next, _ := utf8.DecodeRuneInString(args[from:])
		if strict && strings.ContainsRune(wordsAfterSeparator, next) {
			continue
		}
		question, answer := strings.TrimSpace(args[:i]), strings.TrimSpace(args[from:])
		if question == "" || images == 0 && (answer == "" || answer == question) {
			return Pair{}, false
		}
		return Pair{Question: question, Answer: answer}, true
	}
}

type setRules struct {
	pairLimit, imageBytesLimit             int
	usage, tooManyPairs, tooManyImageBytes string
}

func (r setRules) admit(p Pair, used Usage) error {
	added := 0
	for _, image := range p.Images {
		added += len(image.Data)
	}
	switch {
	case used.Pairs >= r.pairLimit:
		return errTooManyPairs
	case added > 0 && used.ImageBytes+added > r.imageBytesLimit:
		return errTooManyImageBytes
	}
	return nil
}

var (
	personalRules = setRules{
		pairLimit:         30,
		imageBytesLimit:   20 << 20,
		usage:             "用法：我问<问题>你答<回答>，回答可以只有图片",
		tooManyPairs:      "每人在这里最多设置 %d 个问题，先用 不要回答 删掉一些吧",
		tooManyImageBytes: "每人设置的问答里的图片加起来最多 %d MB，先用 不要回答 删掉一些吧",
	}
	groupRules = setRules{
		pairLimit:         100,
		imageBytesLimit:   50 << 20,
		usage:             "用法：有人问<问题>你答<回答>，回答可以只有图片",
		tooManyPairs:      "每个群最多设置 %d 个“有人问”，先用 删除有人问 删掉一些吧",
		tooManyImageBytes: "每个群的“有人问”里的图片加起来最多 %d MB，先用 删除有人问 删掉一些吧",
	}
)

func (s *service) setPersonal(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	return s.set(ctx, call, call.Actor.ID, personalRules)
}

func (s *service) setGroup(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	return s.set(ctx, call, "", groupRules)
}

// 不加空格的消息由识别函数按 strict 认过，所以先按 strict 解析，结果才和识别的一样。
func (s *service) set(ctx context.Context, call plugin.Call, owner string, rules setRules) (plugin.Reply, error) {
	p, ok := parsePair(call.Args, len(call.Images), true)
	if !ok {
		p, ok = parsePair(call.Args, len(call.Images), false)
	}
	if !ok {
		return plugin.Reply{Text: rules.usage}, nil
	}
	if problem := pairProblem(p, len(call.Images)); problem != "" {
		return plugin.Reply{Text: problem}, nil
	}
	images, problem, err := fetchImages(ctx, call.Images)
	if err != nil || problem != "" {
		return plugin.Reply{Text: problem}, err
	}
	p.Images = images
	err = s.pairs.Set(ctx, call.Workspace, owner, p, func(used Usage) error { return rules.admit(p, used) })
	switch {
	case errors.Is(err, errTooManyPairs):
		return plugin.Reply{Text: fmt.Sprintf(rules.tooManyPairs, rules.pairLimit)}, nil
	case errors.Is(err, errTooManyImageBytes):
		return plugin.Reply{Text: fmt.Sprintf(rules.tooManyImageBytes, rules.imageBytesLimit>>20)}, nil
	case err != nil:
		return plugin.Reply{}, err
	}
	return plugin.Reply{Text: "好的我记住“" + p.Question + "”了"}, nil
}

func pairProblem(p Pair, images int) string {
	switch {
	case utf8.RuneCountInString(p.Question) > questionLimit:
		return fmt.Sprintf("问题最多 %d 个字", questionLimit)
	case strings.ContainsFunc(p.Question, linebreak.Is):
		return "问题只能写一行"
	case utf8.RuneCountInString(p.Answer) > answerLimit:
		return fmt.Sprintf("回答最多 %d 个字", answerLimit)
	case images > plugin.ReplyImageLimit:
		return fmt.Sprintf("回答最多带 %d 张图片", plugin.ReplyImageLimit)
	}
	return ""
}

func fetchImages(ctx context.Context, attachments []plugin.ImageAttachment) (images []plugin.Image, problem string, err error) {
	for _, a := range attachments {
		image, err := a.Fetch(ctx, imageBytesLimit)
		switch {
		case errors.Is(err, plugin.ErrImageTooLarge):
			return nil, fmt.Sprintf("每张图片最多 %d MB", imageBytesLimit>>20), nil
		case errors.Is(err, plugin.ErrUnsupportedImage):
			return nil, "图片只能是 PNG、JPEG 或 GIF", nil
		case err != nil:
			return nil, "", fmt.Errorf("下载图片：%w", err)
		}
		images = append(images, image)
	}
	return images, "", nil
}

func (s *service) answer(ctx context.Context, call plugin.Call) (plugin.Reply, bool, error) {
	if call.Args == "" || utf8.RuneCountInString(call.Args) > questionLimit {
		return plugin.Reply{}, false, nil
	}
	p, ok, err := s.pairs.Find(ctx, call.Workspace, call.Actor.ID, call.Args)
	if err != nil || !ok {
		return plugin.Reply{}, false, err
	}
	reply := plugin.Reply{Text: p.Answer, Images: p.Images}
	// 回答里的 <@openid> 留在 Text 里不会 @ 人，平台让它失效，群里看到的是一串字母。
	// 私聊里 Mentions 被忽略，所以回答照原样发出，否则只有 @ 的回答什么也不剩。
	if call.Workspace.Kind == plugin.Group {
		var rest string
		reply.Mentions, rest = plugin.Mentions(p.Answer)
		reply.Text = strings.TrimSpace(rest)
	}
	return reply, true, nil
}

// 命令名后面直接接着问题时，只有真有这个问题才算这条命令，因为“不要回答”这样的话也常出现在聊天里。
func (s *service) isOwnQuestion(ctx context.Context, call plugin.Call) (bool, error) {
	return s.pairs.Has(ctx, call.Workspace, call.Actor.ID, call.Args)
}

func (s *service) isGroupQuestion(ctx context.Context, call plugin.Call) (bool, error) {
	return s.pairs.Has(ctx, call.Workspace, "", call.Args)
}

func (s *service) deletePersonal(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	return s.delete(ctx, call, call.Actor.ID)
}

func (s *service) deleteGroup(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	return s.delete(ctx, call, "")
}

func (s *service) delete(ctx context.Context, call plugin.Call, owner string) (plugin.Reply, error) {
	if call.Args == "" {
		return plugin.Reply{Text: "请在命令后面写上要删除的问题"}, nil
	}
	deleted, err := s.pairs.Delete(ctx, call.Workspace, owner, call.Args)
	switch {
	case err != nil:
		return plugin.Reply{}, err
	case !deleted:
		return plugin.Reply{Text: fmt.Sprintf(notFoundText, call.Args)}, nil
	}
	return plugin.Reply{Text: fmt.Sprintf("我不再回答“%s”了", call.Args)}, nil
}

type memberDeletion struct {
	Question string
}

func questionOf(call plugin.Call) string {
	question := call.Args
	for _, id := range call.Mentioned {
		question = strings.ReplaceAll(question, plugin.Mention(id), "")
	}
	return strings.TrimSpace(question)
}

func (s *service) askQuestion(_ context.Context, call plugin.Call, d *memberDeletion) (plugin.Reply, plugin.Action, error) {
	d.Question = questionOf(call)
	if d.Question == "" {
		return plugin.Reply{Text: askQuestionText}, plugin.Next, nil
	}
	return plugin.Reply{Text: askMemberText}, plugin.Next, nil
}

// 命令带着问题时第 0 步已经问了要删除谁，所以这一步收到的是 @。
func (s *service) takeQuestion(ctx context.Context, call plugin.Call, d *memberDeletion) (plugin.Reply, plugin.Action, error) {
	if d.Question != "" {
		return s.takeMember(ctx, call, d)
	}
	d.Question = questionOf(call)
	if d.Question == "" {
		return plugin.Reply{Text: askQuestionText}, plugin.Retry, nil
	}
	return plugin.Reply{Text: askMemberText}, plugin.Next, nil
}

func (s *service) takeMember(ctx context.Context, call plugin.Call, d *memberDeletion) (plugin.Reply, plugin.Action, error) {
	if len(call.Mentioned) == 0 {
		return plugin.Reply{Text: "请 @ 要删除问题的人，放弃请发送 " + plugin.DialogCancelWord + "~"}, plugin.Retry, nil
	}
	deleted, err := s.pairs.Delete(ctx, call.Workspace, call.Mentioned[0], d.Question)
	switch {
	case err != nil:
		return plugin.Reply{}, 0, err
	case !deleted:
		return plugin.Reply{Text: fmt.Sprintf(notFoundText, d.Question)}, plugin.End, nil
	}
	return plugin.Reply{Text: fmt.Sprintf("我不再回答“%s”这个问题了", d.Question)}, plugin.End, nil
}

type confirmation struct{}

func (s *service) confirmDeleteAll(ctx context.Context, call plugin.Call, _ *confirmation) (plugin.Reply, plugin.Action, error) {
	n, err := s.pairs.Count(ctx, call.Workspace)
	switch {
	case err != nil:
		return plugin.Reply{}, 0, err
	case n == 0:
		return plugin.Reply{Text: noPairsText}, plugin.End, nil
	}
	return plugin.Reply{Text: fmt.Sprintf("确定要删除本群的 %d 条问答吗？发送 %s 继续~", n, confirmWord)}, plugin.Next, nil
}

func (s *service) deleteAll(ctx context.Context, call plugin.Call, _ *confirmation) (plugin.Reply, plugin.Action, error) {
	if call.Args != confirmWord {
		return plugin.Reply{Text: "已取消~"}, plugin.End, nil
	}
	n, err := s.pairs.DeleteAll(ctx, call.Workspace)
	switch {
	case err != nil:
		return plugin.Reply{}, 0, err
	case n == 0:
		return plugin.Reply{Text: noPairsText}, plugin.End, nil
	}
	return plugin.Reply{Text: "已删除本群的所有问答"}, plugin.End, nil
}

func (s *service) listPersonal(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	return s.list(ctx, call.Workspace, call.Actor.ID, "你设置的问题有：", "你还没有设置问题")
}

func (s *service) listGroup(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	return s.list(ctx, call.Workspace, "", "本群设置的“有人问”有：", "本群还没有设置“有人问”")
}

func (s *service) list(ctx context.Context, workspace plugin.Workspace, owner, head, empty string) (plugin.Reply, error) {
	questions, err := s.pairs.Questions(ctx, workspace, owner)
	switch {
	case err != nil:
		return plugin.Reply{}, err
	case len(questions) == 0:
		return plugin.Reply{Text: empty}, nil
	}
	return plugin.Reply{Text: listText(head, questions)}, nil
}

func listText(head string, questions []string) string {
	var b strings.Builder
	b.WriteString(head)
	length := utf8.RuneCountInString(head)
	for i, q := range questions {
		item := q
		if i > 0 {
			item = " | " + q
		}
		length += utf8.RuneCountInString(item)
		if length > listLimit {
			fmt.Fprintf(&b, " | 还有 %d 个没有列出", len(questions)-i)
			break
		}
		b.WriteString(item)
	}
	return b.String()
}
