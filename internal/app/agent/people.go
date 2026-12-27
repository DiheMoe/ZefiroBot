package agent

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	lookupTimeout  = 10 * time.Second
	peopleSearched = 50
	namesListed    = 5
)

func mentionedOr(who string) string {
	if ids, _ := plugin.Mentions(who); len(ids) == 1 {
		return ids[0]
	}
	return strings.TrimSpace(who)
}

func isID(openid, who string) bool {
	return strings.EqualFold(who, openid) || strings.EqualFold(who, plugin.ShortID(openid))
}

func personName(p port.Person) string {
	if p.Nickname == "" {
		return plugin.ShortID(p.OpenID)
	}
	return p.Nickname + "（" + plugin.ShortID(p.OpenID) + "）"
}

// 昵称相近的人只列出来让模型用 ID 再调用一次，不替它选，否则消息会发错人。
func (l *loop) findPerson(ctx context.Context, actor plugin.Actor, who string) (port.Person, string, error) {
	who = mentionedOr(who)
	if who == "" {
		return port.Person{}, "person 不能为空。", nil
	}
	known := slices.Clone(l.mentioned)
	for _, a := range l.speakers {
		known = append(known, a.ID)
	}
	if i := slices.IndexFunc(known, func(id string) bool { return isID(id, who) }); i >= 0 {
		nickname, err := l.s.d.Members.Nickname(ctx, known[i])
		return port.Person{OpenID: known[i], Nickname: nickname}, "", err
	}
	people, refusal, err := l.searchPeople(ctx, actor, who)
	if err != nil || refusal != "" {
		return port.Person{}, refusal, err
	}
	exact := slices.DeleteFunc(slices.Clone(people), func(p port.Person) bool { return !isID(p.OpenID, who) && !strings.EqualFold(p.Nickname, who) })
	switch {
	case len(exact) == 1:
		return exact[0], "", nil
	case len(exact) > 1:
		people = exact
	case len(people) == 0:
		return port.Person{}, "没有找到这个人。只找得到在群里说过话的人。", nil
	}
	names := make([]string, min(len(people), namesListed))
	for i := range names {
		names[i] = personName(people[i])
	}
	return port.Person{}, "没有找到唯一的人，相近的有：" + strings.Join(names, "、") + "。用括号里的 ID 可以指定是哪一个，确定不了就问用户。", nil
}

func (l *loop) searchPeople(ctx context.Context, actor plugin.Actor, who string) ([]port.Person, string, error) {
	if l.workspace.Kind == plugin.Group {
		people, err := l.s.d.Members.GroupPeople(ctx, l.workspace, who, peopleSearched)
		return people, "", err
	}
	if !actor.SuperUser {
		return nil, "没有找到这个人。私聊里只找得到正在和你说话的人。", nil
	}
	su, err := l.s.d.Members.SuperUser(actor)
	if err != nil {
		return nil, "", err
	}
	found, _, err := su.People(ctx, who, 0, peopleSearched)
	people := make([]port.Person, len(found))
	for i, p := range found {
		people[i] = p.Person
	}
	return people, "", err
}
