package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	memoryToolTimeout = 90 * time.Second

	revisedAlreadyText  = "这一轮已经处理过他的话了，改了什么看另一次调用的结果，不要再调用。"
	nothingToReviseText = "没有改记忆：从他自己说的话里看不出要记住、改掉或者忘掉什么，也可能已经记着了。看不懂他指的是什么时，问他一句。要记的是你这次才查到或者写出来的内容时，先回答他，再请他说一声“把刚才的记下来”。"
	revisedText         = "用平常说话的语气告诉他现在记着的是什么，不用念编号。"
	usedEverywhereText  = "他在别的群聊里时你也会用到这条个人记忆，像是不想让别人知道的事时，把这一点告诉他。"
	privateOnlyKeptText = "只在私聊里用的个人记忆在群里改不了，他想全部忘掉时，请他在私聊里再说一次。"
)

func (l *loop) updateMemoryTool() plugin.Tool {
	return plugin.Tool{
		Name: rules.UpdateMemoryTool,
		Description: "按用户说的话改长期记忆。他想让你以后一直记得、改掉或者忘掉一件事时调用，不管他怎么说，例如“我不吃辣，别忘了”“不对，是周六”“这个不用记了”，不要让他发命令。只是随口聊到时不要调用。" +
			"内容由程序从他自己说的话里整理，程序看不到图片，几件事也只调用一次，结果说改了才能告诉他。",
		Params: []plugin.Param{
			plugin.RequesterParam,
			{Name: "picture", Description: "他要你记的内容在他这次发的或者引用的图片里时，写图片里和他的要求有关的内容。", Type: plugin.ParamString},
		},
		Permission: plugin.Everyone,
		Run:        l.updateMemory,
	}
}

func (l *loop) updateMemory(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Requester string `json:"requester"`
		Picture   string `json:"picture"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 update_memory 的参数：%w", err)
	}
	speaker, err := call.Requester(args.Requester)
	if err != nil {
		return toolError("没有改记忆：" + err.Error() + "。"), nil
	}
	request := l.memoryRequest(l.turnSeq, speaker.ID)
	if len(request.Now) == 0 {
		return toolError(nothingToReviseText), nil
	}
	if request.Pictured {
		request.Picture = args.Picture
	}
	if !l.reserveRevision(speaker.ID) {
		return toolError(revisedAlreadyText), nil
	}
	done, err := l.s.d.Memory.Revise(ctx, call.Workspace, speaker, request)
	if err != nil {
		l.releaseRevision(speaker.ID)
		return plugin.ToolReply{}, err
	}
	var lines []string
	personal := false
	for _, m := range done.Saved {
		line := "记下了 " + rules.RenderMemory(m.Memory)
		if m.Replaced != 0 {
			line += fmt.Sprintf("，换掉了原来的 #%d", m.Replaced)
		}
		lines = append(lines, line)
		personal = personal || m.Scope == rules.PersonMemory
	}
	for _, id := range done.Forgotten {
		lines = append(lines, fmt.Sprintf("忘掉了 #%d", id))
	}
	changed := len(lines) > 0
	for _, err := range done.Refused {
		lines = append(lines, "没有改成 "+err.Error())
	}
	if len(lines) == 0 {
		lines = append(lines, nothingToReviseText)
	}
	if changed {
		lines = append(lines, revisedText)
	}
	if personal && call.Workspace.Kind == plugin.Private {
		lines = append(lines, usedEverywhereText)
	}
	if len(done.Forgotten) > 0 && call.Workspace.Kind == plugin.Group {
		lines = append(lines, privateOnlyKeptText)
	}
	return plugin.ToolReply{Text: strings.Join(lines, "\n"), Error: !changed}, nil
}

// 每次都按他这一轮的全部的话整理，所以再来一次会把同样的事重复写下。
func (t *turn) reserveRevision(openid string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.revised[openid] {
		return false
	}
	t.revised[openid] = true
	return true
}

func (t *turn) releaseRevision(openid string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.revised, openid)
}
