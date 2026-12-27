package qq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/api"
	"github.com/DiheMoe/ZerinoBot/message"
	zerinostore "github.com/DiheMoe/ZerinoBot/store"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type partKind string

const (
	cardPart           partKind = "card"
	cardTextPart       partKind = "card-text"
	buttonsPart        partKind = "buttons"
	renderedAnswerPart partKind = "image"
	drawnImagePart     partKind = "picture"
	textPart           partKind = "text"
)

const pictureLostText = "（没有看到图片的话，就是图片没有发出去，请稍后再试）"

// replyRecord 记在 Bot 的 Store 里，几个实例共用，接手的实例照着它只补发没送到的那几条。
// 每一条的 msg_seq 要在记下发法以前预留，补发时沿用，这样已经送达的那一条补发时会被平台丢掉。
// Plans 按回答的文字区分，因为同一条消息可能先后收到失败的提示和真正的回答。
type replyRecord struct {
	Plans      []replyPlan `json:"plans"`
	TypingSent int         `json:"typing,omitempty"`
}

type replyPlan struct {
	Text  string `json:"text"`
	Parts []part `json:"parts"`
}

// Limit 是图片画不成时改发文字分成的最多条数。
// OriginalToken 是图片的原文的令牌，补发时沿用，不再存一份。
// renderedAnswerPart 是画成图片的回答，drawnImagePart 是 Agent 画的图，ImageKey 是它在对象存储里的键。
// Replaced 表示这一条发不成，已经换成紧跟在它后面的几条。
type part struct {
	Seq           int64         `json:"seq"`
	Kind          partKind      `json:"kind"`
	Text          string        `json:"text,omitempty"`
	Limit         int           `json:"limit,omitempty"`
	OriginalToken string        `json:"original,omitempty"`
	ImageKey      string        `json:"picture,omitempty"`
	Rows          []message.Row `json:"rows,omitempty"`
	Sent          bool          `json:"sent,omitempty"`
	Replaced      bool          `json:"replaced,omitempty"`
}

func (p part) isCard() bool {
	return p.Kind == cardPart || p.Kind == cardTextPart
}

type replier struct {
	replies   *AgentReplies
	workspace plugin.Workspace
	msgID     string
	text      string
}

// 补发时 answer.Card 可能是 nil，因为卡片可能已经发出去了，或者任务已经不在待确认的状态，这时跳过记下的卡片。
func (r replier) deliver(ctx context.Context, answer port.AgentReply, shown func()) error {
	plan, err := r.savedPlan(ctx, answer)
	if err != nil {
		return fmt.Errorf("%w：记下回复的发法：%w", port.ErrNotSent, err)
	}
	sent := slices.ContainsFunc(plan.Parts, func(pt part) bool { return pt.Sent })
	var buttonsErr error
	for i := 0; i < len(plan.Parts); i++ {
		pt := plan.Parts[i]
		switch {
		case pt.isCard() && answer.Card == nil:
			continue
		case pt.Sent:
			if pt.isCard() {
				shown()
			}
			continue
		case pt.Replaced:
			continue
		}
		fallback, err := r.send(ctx, pt, answer.Card)
		if fallback != nil {
			replaced, err := r.replace(ctx, pt, fallback)
			if err != nil {
				return failed(sent, fmt.Errorf("换一种发法：%w", err))
			}
			plan = replaced
			continue
		}
		if err != nil && pt.Kind == buttonsPart {
			// 按钮发不出去时还可以发命令确认，所以回答照常发。
			buttonsErr = fmt.Errorf("发送确认卡片的按钮：%w", err)
			continue
		}
		if err != nil {
			r.renumberUndelivered(ctx, pt, err)
			if pt.isCard() {
				return failed(sent, fmt.Errorf("发送确认卡片：%w", err))
			}
			return failed(sent, fmt.Errorf("发送第 %d 条回复：%w", i+1, err))
		}
		sent = true
		if marked, err := r.markSent(ctx, pt.Seq); err != nil {
			r.replies.pictures.Warn(ctx, r.workspace, "记下回复的一条已经发出失败", err)
		} else {
			plan = marked
		}
		if pt.isCard() {
			shown()
		}
	}
	return buttonsErr
}

func (r replier) savedPlan(ctx context.Context, answer port.AgentReply) (replyPlan, error) {
	var numbered []part
	typingSent := -1
	for {
		i := -1
		rec, err := editRecord(ctx, r.replies.pictures.Bot, r.workspace, r.msgID, func(rec *replyRecord) bool {
			if i = rec.planIndex(r.text); i >= 0 || rec.TypingSent != typingSent {
				return false
			}
			rec.Plans = append(rec.Plans, replyPlan{Text: r.text, Parts: numbered})
			i = len(rec.Plans) - 1
			return true
		})
		if err != nil {
			return replyPlan{}, err
		}
		if i >= 0 {
			return rec.Plans[i], nil
		}
		typingSent = rec.TypingSent
		// “正在输入”占不占被动回复次数还没有实测，在那之前按占算，回答少分几条，比后面几条被平台拒收要好。
		built := r.replies.buildParts(ctx, r.workspace, answer, qqmessage.ReplyParts-typingSent)
		if numbered, err = r.number(ctx, built); err != nil {
			return replyPlan{}, err
		}
	}
}

func failed(sent bool, err error) error {
	if sent {
		return err
	}
	return fmt.Errorf("%w：%w", port.ErrNotSent, err)
}

func (r replier) renumberUndelivered(ctx context.Context, pt part, err error) {
	if _, ok := qqmessage.Undelivered(err); !ok {
		return
	}
	if _, err := r.replace(ctx, pt, []part{pt}); err != nil {
		r.replies.pictures.Warn(ctx, r.workspace, "给没有送达的一条回复换序号失败", err)
	}
}

// fallback 不为 nil 时这一条发不成，要换成 fallback 里的几条。
func (r replier) send(ctx context.Context, pt part, card *taskrules.Task) (fallback []part, err error) {
	a := r.replies
	sendImage := func(m *message.Message) error { return r.sendWithSeq(ctx, pt.Seq, m) }
	switch pt.Kind {
	case cardPart:
		text := message.EscapeTags(cardText(*card))
		// 没有配置渲染服务时直接发文字，不换成 cardTextPart，这样省下预留一个新的序号和改一次记录。
		if !a.pictures.Enabled() {
			return nil, r.sendWithSeq(ctx, pt.Seq, message.Text(text))
		}
		draw := func() ([]byte, error) {
			doc := cardDocument(*card)
			doc.QRCode = a.pictures.QRCode(pt.OriginalToken)
			// 截短的卡片会让超级用户确认一个他没看全的任务，所以用不截短的 Whole，一张图放不下时改发文字。
			return a.pictures.Whole(ctx, doc)
		}
		if done, err := a.pictures.DrawAndSend(ctx, r.workspace, draw, sendImage, "确认卡片发不成图片，改发文字"); done {
			return nil, err
		}
		// 卡片上是任务的原文，要按纯文字发，因为 Markdown 会把原文里的符号排成别的样子，用户核对不了。
		return []part{{Kind: cardTextPart, Text: text}}, nil
	case cardTextPart:
		return nil, r.sendWithSeq(ctx, pt.Seq, message.Text(pt.Text))
	case buttonsPart:
		return nil, r.sendWithSeq(ctx, pt.Seq, message.Markdown(pt.Text).WithKeyboard(&message.Keyboard{Rows: pt.Rows}))
	case renderedAnswerPart:
		if done, err := a.pictures.Reply(ctx, r.workspace, pt.Text, pt.OriginalToken, sendImage); done {
			return nil, err
		}
		return a.textParts(ctx, r.workspace, pt.Text, pt.Limit, nil), nil
	case drawnImagePart:
		load := func() ([]byte, error) { return a.images.Get(ctx, pt.ImageKey) }
		done, err := a.pictures.SendImage(ctx, r.workspace, load, sendImage, "画好的图片发不出去，改发一行说明")
		if _, undelivered := qqmessage.Undelivered(err); done && (err == nil || undelivered || ctx.Err() != nil) {
			return nil, err
		}
		if done {
			// 图片可能已经发出去了，所以说明里不断定，后面的回答也照常发。
			a.pictures.Warn(ctx, r.workspace, "不确定画好的图片有没有发出去，加发一行说明", err)
		}
		return []part{{Kind: textPart, Text: pictureLostText}}, nil
	}
	if len(pt.Rows) == 0 {
		return nil, r.sendWithSeq(ctx, pt.Seq, message.Markdown(pt.Text))
	}
	err = r.sendWithSeq(ctx, pt.Seq, message.Markdown(pt.Text).WithKeyboard(&message.Keyboard{Rows: pt.Rows}))
	if !qqmessage.Refused(err) {
		return nil, err
	}
	// 平台拒收按钮时回答不能跟着丢，按钮能做的事都还有命令可以做。
	a.pictures.Warn(ctx, r.workspace, "回答挂不上按钮，改成不带按钮发", err)
	return []part{{Kind: textPart, Text: pt.Text}}, nil
}

func (r replier) sendWithSeq(ctx context.Context, seq int64, m *message.Message) error {
	err := sendReply(ctx, r.replies.pictures.Bot, r.workspace, r.msgID, seq, m)
	// 序号用过了说明这一条之前已经发出去了，因为每一条的序号都是预留的，只有这一条用。
	// ReplyMessage 只在它自己重试时这样算，第一次请求就碰上时返回错误，但接手的副本补发时，这一条可能已经被别的副本发出去了。
	if errors.Is(err, api.ErrDuplicateMsgSeq) {
		return nil
	}
	return err
}

func (r replier) markSent(ctx context.Context, seq int64) (replyPlan, error) {
	return r.update(ctx, func(rec *replyRecord) int {
		i := rec.planIndex(r.text)
		if i < 0 {
			return i
		}
		if j := rec.Plans[i].indexOf(seq); j >= 0 {
			rec.Plans[i].Parts[j].Sent = true
		}
		return i
	})
}

// 换上去的几条要用新预留的序号，因为发过请求的序号可能已经算用过了，平台明确没有收下时也一样。
// 两个实例同时发同一个回答、只有一边换了发法时，用户可能把这一条的两种发法都看到。
func (r replier) replace(ctx context.Context, pt part, fallback []part) (replyPlan, error) {
	numbered, err := r.number(ctx, fallback)
	if err != nil {
		return replyPlan{}, err
	}
	return r.update(ctx, func(rec *replyRecord) int {
		i := rec.planIndex(r.text)
		if i < 0 {
			return i
		}
		parts := rec.Plans[i].Parts
		j := rec.Plans[i].indexOf(pt.Seq)
		if j < 0 || parts[j].Replaced || parts[j].Sent {
			return i
		}
		parts[j].Replaced = true
		rec.Plans[i].Parts = slices.Insert(parts, j+1, numbered...)
		return i
	})
}

// change 返回这个回答的方案在 Plans 里的位置，返回 -1 时什么也不改。
func (r replier) update(ctx context.Context, change func(*replyRecord) int) (replyPlan, error) {
	i := -1
	rec, err := editRecord(ctx, r.replies.pictures.Bot, r.workspace, r.msgID, func(rec *replyRecord) bool {
		i = change(rec)
		return i >= 0
	})
	if err != nil {
		return replyPlan{}, err
	}
	if i < 0 {
		return replyPlan{}, errors.New("回复的记录里没有这个回答")
	}
	return rec.Plans[i], nil
}

func editRecord(ctx context.Context, bot *zerino.Bot, workspace plugin.Workspace, msgID string, change func(*replyRecord) bool) (replyRecord, error) {
	store := bot.StoreFor("reply")
	key := string(workspace.Kind) + ":" + workspace.ID + ":" + msgID
	for {
		getCtx, cancel := context.WithTimeout(ctx, storeTimeout)
		old, err := store.Get(getCtx, key)
		cancel()
		if errors.Is(err, zerinostore.ErrNotFound) {
			old, err = nil, nil
		}
		if err != nil {
			return replyRecord{}, fmt.Errorf("读取回复的记录：%w", err)
		}
		var rec replyRecord
		if old != nil {
			if err := json.Unmarshal(old, &rec); err != nil {
				return replyRecord{}, fmt.Errorf("解析回复的记录：%w", err)
			}
		}
		if !change(&rec) {
			return rec, nil
		}
		val, err := json.Marshal(rec)
		if err != nil {
			return replyRecord{}, fmt.Errorf("编码回复的记录：%w", err)
		}
		// 过了被动回复的时间，记下的序号也用不上了，所以记录只留这么久。
		swapCtx, cancel := context.WithTimeout(ctx, storeTimeout)
		swapped, err := store.CompareAndSwap(swapCtx, key, old, val, qqmessage.ReplyWindow)
		cancel()
		if err != nil {
			return replyRecord{}, fmt.Errorf("保存回复的记录：%w", err)
		}
		if swapped {
			return rec, nil
		}
	}
}

func (rec *replyRecord) planIndex(text string) int {
	return slices.IndexFunc(rec.Plans, func(p replyPlan) bool { return p.Text == text })
}

func (p replyPlan) indexOf(seq int64) int {
	return slices.IndexFunc(p.Parts, func(pt part) bool { return pt.Seq == seq })
}

func (r replier) number(ctx context.Context, parts []part) ([]part, error) {
	if len(parts) == 0 {
		return parts, nil
	}
	first, err := reserveSeqs(ctx, r.replies.pictures.Bot, r.msgID, len(parts))
	if err != nil {
		return nil, err
	}
	numbered := slices.Clone(parts)
	for i := range numbered {
		numbered[i].Seq = first + int64(i)
	}
	return numbered, nil
}

// 要在 editRecord 外面调用，否则 editRecord 的比较交换重试时会多预留序号。
func reserveSeqs(ctx context.Context, bot *zerino.Bot, msgID string, n int) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	first, err := bot.ReserveSeqs(ctx, msgID, n)
	if err != nil {
		return 0, fmt.Errorf("预留回复的序号：%w", err)
	}
	return first, nil
}

// 没有确认卡片时，插件的按钮挂在回答的最后一条文字上，所以有按钮的回答不画成图片。
func (a *AgentReplies) buildParts(ctx context.Context, workspace plugin.Workspace, answer port.AgentReply, limit int) []part {
	card, text := answer.Card, answer.Text
	keyboard := a.keyboard(ctx, workspace, card, answer.Buttons)
	var rows []message.Row
	// 按钮被拒收时最后一条要不带按钮重发一次，或者按钮要单独发一条，都多用一次被动回复。
	if keyboard != nil {
		rows = keyboard.Rows
		limit--
	}
	reply := func(limit int, rows []message.Row) []part {
		var parts []part
		if answer.Image != "" {
			parts = append(parts, part{Kind: drawnImagePart, ImageKey: answer.Image})
			limit--
		}
		// SplitReply 的 limit 小于 1 时不限条数，所以回答至少按一条算。
		limit = max(limit, 1)
		if rows == nil && a.pictures.Wants(text) {
			return append(parts, part{Kind: renderedAnswerPart, Text: text, Limit: limit, OriginalToken: a.pictures.SaveOriginal(ctx, workspace, "", text)})
		}
		return append(parts, a.textParts(ctx, workspace, text, limit, rows)...)
	}
	if card == nil {
		return reply(limit, rows)
	}
	doc := cardDocument(*card)
	parts := []part{{Kind: cardPart, OriginalToken: a.pictures.SaveOriginal(ctx, workspace, doc.Title, originalOf(doc))}}
	limit--
	// 按钮能挂在回答的最后一条文字上时不单独发一条，这样一个任务可以少占一条消息。
	if strings.TrimSpace(text) != "" && !a.pictures.Wants(text) {
		return append(parts, reply(limit, rows)...)
	}
	parts = append(parts, part{Kind: buttonsPart, Text: cardNote(*card), Rows: rows})
	return append(parts, reply(limit, nil)...)
}

func (a *AgentReplies) textParts(ctx context.Context, workspace plugin.Workspace, text string, limit int, rows []message.Row) []part {
	texts, omitted := qqmessage.SplitReply(text, limit)
	if omitted {
		a.pictures.Bot.Logger().DebugContext(ctx, "回复太长，后面的部分已省略",
			"workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID, "runes", utf8.RuneCountInString(text))
	}
	parts := make([]part, len(texts))
	for i, t := range texts {
		parts[i] = part{Kind: textPart, Text: message.EscapeTags(t)}
	}
	if len(parts) > 0 {
		parts[len(parts)-1].Rows = rows
	}
	return parts
}
