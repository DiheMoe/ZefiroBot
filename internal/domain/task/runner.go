package task

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/hiddenchar"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
)

const (
	TextLimit     = 1500
	RunnerTimeout = time.Minute

	targetLimit     = 200
	maxRepos        = 50
	maxVersionRunes = 64
	maxBlankLines   = 3
)

var (
	ErrText       = refusal.New(refusal.Invalid, fmt.Sprintf("任务原文不能为空，最长 %d 个字", TextLimit))
	ErrHiddenText = refusal.New(refusal.Invalid, fmt.Sprintf("任务原文不能包含不可见字符，例如零宽字符、文字方向控制字符和空白占位符，连续空行最多 %d 行", maxBlankLines))
	ErrTarget     = refusal.New(refusal.Invalid, "目标必须是已登记的仓库名，或 https:// 开头的仓库地址")
	ErrRunner     = refusal.New(refusal.Invalid, "Runner 的编号、版本或者仓库名不合法")
)

// Runner 把 https 地址映射成数据目录下的一个路径，沙箱里的 git 也拿它去克隆。
// 所以主机名和每一段路径只允许字母、数字和少数几个符号，开头不能是点或连字符，这样拼不出 ..，也不会被当成命令的选项。
var (
	namePattern   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)
	remotePattern = regexp.MustCompile(`^https://[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+(/[A-Za-z0-9_~][A-Za-z0-9._-]*)+$`)
)

func invisible(r rune) bool {
	return hiddenchar.Is(r) || hiddenchar.Blank(r)
}

// 超级用户确认之前要能在一张卡片上一眼看完原文，否则他可能放行没有看到的要求。
// 所以原文不能太长，不能有看不见的字符，也不能连着空太多行，把后面的内容挤到屏幕外。
func CheckText(text string) error {
	switch {
	case strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > TextLimit || strings.ContainsRune(text, 0):
		return ErrText
	case strings.ContainsFunc(text, invisible) || longestBlankRun(text) > maxBlankLines:
		return ErrHiddenText
	}
	return nil
}

// 客户端可能把这些字符都显示成换行。
const lineBreaks = "\n\r\v\f\u0085\u2028\u2029"

func longestBlankRun(text string) int {
	text = strings.Map(func(r rune) rune {
		if strings.ContainsRune(lineBreaks, r) {
			return '\n'
		}
		return r
	}, strings.ReplaceAll(text, "\r\n", "\n"))
	longest, run := 0, 0
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return longest
}

func CheckTarget(target string, repos []string) error {
	switch {
	case target == "", slices.Contains(repos, target):
		return nil
	case len(target) <= targetLimit && remotePattern.MatchString(target):
		return nil
	}
	return ErrTarget
}

type Runner struct {
	ID      string
	Version string
	Repos   []string
	SeenAt  time.Time
}

func CheckRunner(r Runner) error {
	if !namePattern.MatchString(r.ID) || utf8.RuneCountInString(r.Version) > maxVersionRunes || strings.ContainsRune(r.Version, 0) || len(r.Repos) > maxRepos {
		return ErrRunner
	}
	for _, repo := range r.Repos {
		if !namePattern.MatchString(repo) {
			return ErrRunner
		}
	}
	return nil
}

func (r Runner) online(now time.Time) bool {
	return now.Sub(r.SeenAt) < RunnerTimeout
}

func Online(runners []Runner, now time.Time) bool {
	return slices.ContainsFunc(runners, func(r Runner) bool { return r.online(now) })
}

// 没有 Runner 在线时也返回最近出现的那个报上来的仓库，否则这时发起不了以已登记仓库为目标的任务。
func KnownRepos(runners []Runner, now time.Time) []string {
	var latest time.Time
	for _, r := range runners {
		if r.SeenAt.After(latest) {
			latest = r.SeenAt
		}
	}
	var repos []string
	for _, r := range runners {
		if r.SeenAt.Equal(latest) || r.online(now) {
			repos = append(repos, r.Repos...)
		}
	}
	slices.Sort(repos)
	return slices.Compact(repos)
}
