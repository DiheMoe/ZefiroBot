package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	chatSearchHits     = 8
	chatListed         = 30
	chatSearchHitRunes = 200
	noHitsText         = "没有搜到相关的内容。"
	noTermsText        = "query 里没有能搜的字。"
	shortTermText      = "单个汉字搜不了，至少要有两个连着的汉字，或者字母和数字。"
	noConditionText    = "query、person、since 和 until 至少写一个。"
	chatTimeText       = "since 和 until 要写成 2026-12-20 或者 2026-12-20 15:04。"
)

var moreChatText = fmt.Sprintf("只列出了最后 %d 条，要看更早的，把 until 改早再搜。", chatListed)

func (l *loop) chatSearchTool() plugin.Tool {
	return plugin.Tool{
		Name:        rules.ChatSearchTool,
		Description: "搜索当前聊天以前的记录，找以前聊过的事或者摘要里没有的细节。条件至少写一个，不写 query 时按时间列出。群里只存了向你提问前半小时内的群聊，不是全部。",
		Params: []plugin.Param{
			{Name: "query", Description: "要搜的词，用空格隔开，例如“上海 出差”，不能只写单个汉字。", Type: plugin.ParamString},
			{Name: "person", Description: "只找谁说的，写 ID 或者它的前 8 位，不知道时写完整的昵称。", Type: plugin.ParamString},
			{Name: "since", Description: "从什么时候开始，北京时间，例如 2026-12-20 或者 2026-12-20 15:04。", Type: plugin.ParamString},
			{Name: "until", Description: "到什么时候为止，写法和 since 一样，写到的那一天或者那一分钟也算在内。", Type: plugin.ParamString},
		},
		Returns:    `{"logs": 聊天记录的数组}。每一项是一行文字，例如“[对你说的｜小明｜1A2B3C4D｜2026-12-20 周日 15:04] 周报写完了”和“[你的回答｜2026-12-20 周日 15:04] 记住了”。`,
		Permission: plugin.Everyone,
		Run:        l.chatSearch,
	}
}

func (l *loop) chatSearch(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Query  string `json:"query"`
		Person string `json:"person"`
		Since  string `json:"since"`
		Until  string `json:"until"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 chat_search 的参数：%w", err)
	}
	since, sinceOK := parseChatTime(args.Since, false)
	until, untilOK := parseChatTime(args.Until, true)
	q := port.ChatQuery{Text: strings.TrimSpace(args.Query), Since: since, Until: until}
	switch {
	case !sinceOK || !untilOK:
		return toolError(chatTimeText), nil
	case strings.TrimSpace(args.Person) != "":
		p, refusal, err := l.findPerson(ctx, call.Actor, args.Person)
		if err != nil || refusal != "" {
			return toolError(refusal), err
		}
		q.SpeakerID = p.OpenID
	case q == port.ChatQuery{}:
		return toolError(noConditionText), nil
	}
	limit := chatSearchHits
	if q.Text == "" {
		limit = chatListed
	}
	texts, terms, err := l.s.d.Conversation.SearchChat(ctx, l.workspace, q, time.Now(), limit)
	switch {
	case errors.Is(err, port.ErrNoSearchTerms):
		return toolError(noTermsText), nil
	case errors.Is(err, port.ErrChatQueryTooShort):
		return toolError(shortTermText), nil
	case err != nil:
		return plugin.ToolReply{}, err
	}
	if q.Text == "" {
		slices.Reverse(texts)
	}
	lines := make([]string, len(texts))
	for i, t := range texts {
		lines[i] = rules.RenderSearchHit(t, terms, chatSearchHitRunes)
	}
	text := noHitsText
	if len(lines) > 0 {
		text = "下面是搜到的聊天记录。\n\n" + strings.Join(lines, "\n")
	}
	if len(lines) == chatListed {
		text += "\n\n" + moreChatText
	}
	data, err := json.Marshal(struct {
		Logs []string `json:"logs"`
	}{lines})
	return plugin.ToolReply{Text: text, Data: data}, err
}

// text 为空时返回 nil。
// end 为 true 时返回那一天或者那一分钟结束的时刻。
func parseChatTime(text string, end bool) (at *time.Time, ok bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, true
	}
	for layout, span := range map[string]time.Duration{time.DateOnly: 24 * time.Hour, "2006-01-02 15:04": time.Minute} {
		if t, err := time.ParseInLocation(layout, text, timezone.Beijing); err == nil {
			if end {
				t = t.Add(span)
			}
			return &t, true
		}
	}
	return nil, false
}
