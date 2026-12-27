package web

import (
	"net/http"

	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

const conversationTurns = 10

// 超级用户能看任何一个工作区，所以按他在自己私聊里的身份检查权限，不按路径里的工作区。
func (h *handler) routeConversation(route func(string, endpoint)) {
	route("GET workspaces/{kind}/{id}/conversation", h.signedIn(asSuperUser(h, h.Agent.SuperUser, h.conversationPage)))
}

func (h *handler) conversationPage(w http.ResponseWriter, r *http.Request, su *agent.SuperUser) error {
	workspace, err := pathWorkspace(r, r.PathValue("kind"))
	if err != nil {
		return err
	}
	before, err := pageBefore(r, "条目的序号")
	if err != nil {
		return err
	}
	page, err := su.ConversationPage(r.Context(), workspace, before, conversationTurns)
	if err != nil {
		return err
	}
	out := api.ConversationPage{Turns: make([][]api.ConversationEntry, len(page.Turns)), More: page.More}
	for i, turn := range page.Turns {
		out.Turns[i] = make([]api.ConversationEntry, len(turn))
		for j, e := range turn {
			out.Turns[i][j] = conversationEntryOf(e, page.Providers)
		}
	}
	return reply(w, http.StatusOK, out)
}

func conversationEntryOf(e agentrules.Entry, providers map[int64]string) api.ConversationEntry {
	out := api.ConversationEntry{Seq: e.Seq, At: e.At}
	switch {
	case e.Start != nil:
		out.Start = &api.ConversationStart{
			Summary:      e.Start.Summary,
			FirstKept:    e.Start.FirstKept,
			PrunedBefore: e.Start.PrunedBefore,
			Memory:       recalledOf(e.Start.Recalls),
			Skills:       conversationSkillsOf(e.Start.Skills),
		}
	case e.Reply != nil:
		reply := api.ConversationReply{
			Provider:   providers[e.Reply.ProviderID],
			Model:      e.Reply.Model,
			Effort:     efforts[e.Reply.Effort],
			StopReason: stopReasons[e.Reply.StopReason],
			Text:       e.Reply.Text,
			Uses:       make([]api.ToolUse, len(e.Reply.Uses)),
			Final:      e.Reply.Final(),
			Answered:   agentrules.Answered(e.Reply.StopReason, e.Reply.Text),
		}
		for i, u := range e.Reply.Uses {
			reply.Uses[i] = api.ToolUse{Name: u.Name, Args: string(u.Args)}
			if u.Name == agentrules.RunCodeTool {
				reply.Uses[i].Code, _ = agentrules.ScriptCode(u.Args)
			}
		}
		out.Reply = &reply
	case e.Results != nil:
		out.Results = make([]api.ToolResult, len(e.Results))
		for i, res := range e.Results {
			out.Results[i] = api.ToolResult{Name: res.Name, Error: res.Error, Text: res.Text}
			if res.Script != nil {
				for _, c := range res.Script.Calls {
					out.Results[i].ScriptCalls = append(out.Results[i].ScriptCalls, api.ScriptCall{Name: c.Name, Args: c.Args, Error: c.Error, DurationMS: c.Duration.Milliseconds()})
				}
			}
		}
		out.Restored = e.RestoredResults()
	default:
		user := api.ConversationUser{
			Messages:    make([]api.ConversationMessage, len(e.User)),
			Recalls:     recalledOf(e.Recalls),
			Forgotten:   append([]int64{}, e.Forgotten...),
			TaskUpdates: append([]string{}, e.TaskUpdates...),
		}
		for i, m := range e.User {
			user.Messages[i] = api.ConversationMessage{
				SpeakerID: m.SpeakerID,
				Nickname:  m.Nickname,
				At:        m.At,
				Addressed: m.Addressed,
				Text:      m.Text,
				Voices:    append([]string{}, m.Voices...),
				Images:    conversationImagesOf(m.Images, m.Addressed),
			}
			if q := m.Quote; q != nil {
				user.Messages[i].Quote = &api.ConversationQuote{Text: q.Text, Voices: append([]string{}, q.Voices...), Images: conversationImagesOf(q.Images, m.Addressed)}
			}
		}
		out.User = &user
	}
	return out
}

func conversationSkillsOf(skills []skill.Summary) []api.ConversationSkill {
	out := make([]api.ConversationSkill, len(skills))
	for i, s := range skills {
		out[i] = api.ConversationSkill{Name: s.Name, Description: s.Description}
	}
	return out
}

var stopReasons = map[agentrules.StopReason]string{
	agentrules.StopEnd:       api.StopEnd,
	agentrules.StopMaxTokens: api.StopMaxTokens,
	agentrules.StopRefusal:   api.StopRefusal,
	agentrules.StopToolUse:   api.StopToolUse,
	agentrules.StopOther:     api.StopOther,
}

var imageStates = map[agentrules.ImageState]string{
	agentrules.ImageStored:      api.ImageStored,
	agentrules.ImageInChat:      api.ImageInChat,
	agentrules.ImageUnreadable:  api.ImageUnreadable,
	agentrules.ImageOverLimit:   api.ImageOverLimit,
	agentrules.ImageDisabled:    api.ImageDisabled,
	agentrules.ImageUnsupported: api.ImageUnsupported,
}

func conversationImagesOf(images []agentrules.Image, addressed bool) []api.ConversationImage {
	out := make([]api.ConversationImage, len(images))
	for i, img := range images {
		state := img.State(addressed)
		out[i] = api.ConversationImage{State: imageStates[state]}
		if state == agentrules.ImageStored {
			out[i].Width, out[i].Height = img.Width, img.Height
		}
	}
	return out
}

var memoryScopes = map[agentrules.MemoryScope]string{
	agentrules.GlobalMemory: api.MemoryGlobal,
	agentrules.GroupMemory:  api.MemoryWorkspace,
	agentrules.PersonMemory: api.MemoryPerson,
}

func recalledOf(recalls []agentrules.Recall) []api.RecalledMemory {
	out := make([]api.RecalledMemory, len(recalls))
	for i, r := range recalls {
		out[i] = api.RecalledMemory{Scope: memoryScopes[r.Scope], SubjectOpenID: r.Subject, Text: r.Text}
	}
	return out
}
