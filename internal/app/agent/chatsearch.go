package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	chatSearchHits     = 8
	chatSearchHitRunes = 200
	noHitsText         = "没有搜到相关的内容。"
	noTermsText        = "query 里没有能搜的字。"
	shortTermText      = "单个汉字搜不了，至少要有两个连着的汉字，或者字母和数字。"
)

func (s *Service) chatSearchTool() plugin.Tool {
	return plugin.Tool{
		Name:        rules.ChatSearchTool,
		Description: "搜索当前聊天以前的记录，找以前聊过的事或者摘要里没有的细节。",
		Params: []plugin.Param{
			{Name: "query", Description: "要搜的词，用空格隔开，例如“上海 出差”，不能只写单个汉字。", Type: plugin.ParamString, Required: true},
		},
		Returns:    `{"logs": 聊天记录的数组}。每一项是一行文字，例如“[对你说的｜小明｜1A2B3C4D｜2026-12-20 周日 15:04] 周报写完了”和“[你的回答｜2026-12-20 周日 15:04] 记住了”。`,
		Permission: plugin.Everyone,
		Run:        s.chatSearch,
	}
}

func (s *Service) chatSearch(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 chat_search 的参数：%w", err)
	}
	texts, terms, err := s.d.Conversation.SearchChat(ctx, call.Workspace, args.Query, time.Now(), chatSearchHits)
	switch {
	case errors.Is(err, port.ErrNoSearchTerms):
		return toolError(noTermsText), nil
	case errors.Is(err, port.ErrChatQueryTooShort):
		return toolError(shortTermText), nil
	case err != nil:
		return plugin.ToolReply{}, err
	}
	lines := make([]string, len(texts))
	for i, t := range texts {
		lines[i] = rules.RenderSearchHit(t, terms, chatSearchHitRunes)
	}
	text := noHitsText
	if len(lines) > 0 {
		text = "下面是搜到的聊天记录。\n\n" + strings.Join(lines, "\n")
	}
	data, err := json.Marshal(struct {
		Logs []string `json:"logs"`
	}{lines})
	return plugin.ToolReply{Text: text, Data: data}, err
}
