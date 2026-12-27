package web

import (
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	accountrules "github.com/DiheMoe/ZefiroBot/internal/domain/account"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func TestTheWebIsGivenTheSameLimitsTheMainProgramEnforces(t *testing.T) {
	text := func(n int) string { return strings.Repeat("字", n) }
	accepts := func(name string, n int, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s: the main program refuses %d", name, n)
		}
	}
	refuses := func(name string, n int, ok bool) {
		t.Helper()
		if ok {
			t.Errorf("%s: the main program accepts %d", name, n)
		}
	}

	persona := func(n int) bool { return agentrules.CheckPersona(text(n)) == nil }
	accepts("characters of a persona", api.MaxPersonaRunes, persona(api.MaxPersonaRunes))
	refuses("characters of a persona", api.MaxPersonaRunes+1, persona(api.MaxPersonaRunes+1))

	message := func(n int) bool { return taskrules.CheckMessage(text(n)) == nil }
	accepts("characters of a task message", api.MaxTaskMessageRunes, message(api.MaxTaskMessageRunes))
	refuses("characters of a task message", api.MaxTaskMessageRunes+1, message(api.MaxTaskMessageRunes+1))

	limit := func(n int) bool { return agentrules.CheckContextLimits(n, api.MinContextKeepTokens) == nil }
	accepts("context limit", api.MinContextLimitTokens, limit(api.MinContextLimitTokens))
	refuses("context limit", api.MinContextLimitTokens-1, limit(api.MinContextLimitTokens-1))
	accepts("context limit", api.MaxContextLimitTokens, limit(api.MaxContextLimitTokens))
	refuses("context limit", api.MaxContextLimitTokens+1, limit(api.MaxContextLimitTokens+1))
	keep := func(n int) bool { return agentrules.CheckContextLimits(api.MaxContextLimitTokens, n) == nil }
	accepts("kept tokens", api.MinContextKeepTokens, keep(api.MinContextKeepTokens))
	refuses("kept tokens", api.MinContextKeepTokens-1, keep(api.MinContextKeepTokens-1))

	logger := slog.New(slog.DiscardHandler)
	accounts := account.New(account.Deps{Accounts: &recordingAccounts{}, Members: notBannedMembers(logger), Logger: logger})
	password := func(n int) bool {
		err := accounts.ChangePassword(t.Context(), accountrules.Session{OpenID: "u"}, text(n), text(n), "")
		if !errors.Is(err, account.ErrSamePassword) && !errors.Is(err, account.ErrPasswordLength) {
			t.Fatalf("changing to the same password of %d characters: %v", n, err)
		}
		return errors.Is(err, account.ErrSamePassword)
	}
	accepts("characters of a password", api.MinPasswordRunes, password(api.MinPasswordRunes))
	refuses("characters of a password", api.MinPasswordRunes-1, password(api.MinPasswordRunes-1))
	accepts("characters of a password", api.MaxPasswordRunes, password(api.MaxPasswordRunes))
	refuses("characters of a password", api.MaxPasswordRunes+1, password(api.MaxPasswordRunes+1))

	name := func(n int) bool {
		err := accounts.SetAccountName(t.Context(), accountrules.Session{OpenID: "u"}, text(n))
		if err != nil && !errors.Is(err, account.ErrAccountName) {
			t.Fatalf("setting an account name of %d characters: %v", n, err)
		}
		return err == nil
	}
	accepts("characters of an account name", api.MinAccountNameRunes, name(api.MinAccountNameRunes))
	refuses("characters of an account name", api.MinAccountNameRunes-1, name(api.MinAccountNameRunes-1))
	accepts("characters of an account name", api.MaxAccountNameRunes, name(api.MaxAccountNameRunes))
	refuses("characters of an account name", api.MaxAccountNameRunes+1, name(api.MaxAccountNameRunes+1))

	if api.MaxSkillZipBytes != skill.MaxZipBytes || api.MaxSkillFileBytes != skill.MaxFileBytes {
		t.Errorf("the protocol limits skills to a %d-byte zip and %d-byte files, the domain to %d and %d", api.MaxSkillZipBytes, api.MaxSkillFileBytes, skill.MaxZipBytes, skill.MaxFileBytes)
	}
}

func TestTheWebIsGivenThePluginIDTheAgentRegisters(t *testing.T) {
	if api.AgentPlugin != agent.Descriptor.ID {
		t.Errorf("the protocol says the agent's plugin ID is %q, the agent registers %q", api.AgentPlugin, agent.Descriptor.ID)
	}
}
