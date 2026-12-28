package runner

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/rmtree"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const (
	patchFile  = "uncommitted.patch"
	stderrTail = 4 << 10
	// 够主程序重启一次，再从头发布一遍。
	publishPatience = 5 * time.Minute
)

var basePattern = regexp.MustCompile(`^task/[0-9]+$`)

func taskName(taskID int64) string {
	return strconv.FormatInt(taskID, 10)
}

func (r *Runner) taskDir(taskID int64) string {
	return filepath.Join(r.cfg.DataDir, "tasks", taskName(taskID))
}

func (r *Runner) outDir(taskID int64) string {
	return filepath.Join(r.taskDir(taskID), "out")
}

func (r *Runner) workDir(taskID int64) string {
	return filepath.Join(r.taskDir(taskID), "workspace")
}

func (r *Runner) relativeToDataDir(path string) string {
	rel, _ := filepath.Rel(r.cfg.DataDir, path)
	return rel
}

// 三种目标的裸仓库各占数据目录下的一块地方，互不包含，否则一个目标的裸仓库可能建在另一个的里面。
// https 地址里的斜杠换成加号。
// 地址的每一段都没有加号，所以不同的地址得到不同的名字，而且都是 remotes 下面的一层目录。
func (r *Runner) bareRepo(target string) string {
	if address, ok := strings.CutPrefix(target, "https://"); ok {
		return filepath.Join(r.cfg.DataDir, "remotes", strings.ReplaceAll(address, "/", "+")+".git")
	}
	if target == "" {
		return filepath.Join(r.cfg.DataDir, "scratch.git")
	}
	return filepath.Join(r.cfg.DataDir, "repos", target+".git")
}

// 目标和起点来自主程序，Runner 要拿它们拼路径，所以不管主程序有没有查过，这里都再查一遍。
func (r *Runner) sandboxSpec(task api.Task) (SandboxSpec, api.FailureKind) {
	references := maps.Clone(r.cfg.Repos)
	delete(references, task.Target)
	// 网页和它的源代码会公开，所以网页任务看不到别的仓库。
	if task.Kind == api.KindWebsite {
		references = nil
	}
	spec := SandboxSpec{
		TaskID:     task.ID,
		Kind:       task.Kind,
		Repo:       r.cfg.Repos[task.Target],
		Base:       task.Base,
		References: references,
		WorkDir:    r.workDir(task.ID),
		Out:        r.outDir(task.ID),
		Command:    r.codingAgent.Command(),
		Env:        r.codingAgent.Env(),
		Memory:     sandboxMemory,
		CPUs:       sandboxCPUs,
		Processes:  sandboxProcesses,
	}
	address, remote := strings.CutPrefix(task.Target, "https://")
	if remote {
		spec.Remote = task.Target
	}
	switch {
	case remote && slices.ContainsFunc(strings.Split(address, "/"), dotSegment):
		return SandboxSpec{}, api.FailureBadTarget
	case task.Target != "" && !remote && spec.Repo == "":
		return SandboxSpec{}, api.FailureNoRepo
	case task.Base != "" && !basePattern.MatchString(task.Base):
		return SandboxSpec{}, api.FailureBadBase
	case task.Base != "":
		spec.Repo = r.bareRepo(task.Target)
		if _, err := os.Stat(filepath.Join(spec.Repo, "HEAD")); err != nil {
			return SandboxSpec{}, api.FailureNoBase
		}
	}
	return spec, ""
}

func dotSegment(s string) bool {
	return s == "" || s == "." || s == ".."
}

func (j *job) collect(ctx context.Context, result *api.ResultRequest) {
	r, name := j.r, taskName(j.task.ID)
	keep := false
	reportUnsaved := func(kind api.FailureKind, err error) {
		j.log.ErrorContext(ctx, "沙箱留下的东西没能存下来，文件还在输出目录里", "failure", kind, "error", r.codingAgent.Redact(err.Error()))
		keep = true
		if result.Status == api.StatusSucceeded {
			result.Status = api.StatusFailed
		}
		result.Failures = append(result.Failures, api.Failure{Kind: kind, Path: r.relativeToDataDir(r.outDir(j.task.ID))})
	}
	patch := filepath.Join(r.taskDir(j.task.ID), patchFile)
	saved, err := j.sandbox.SavePatch(patch)
	if saved {
		result.PatchPath = r.relativeToDataDir(patch)
	}
	if err != nil {
		reportUnsaved(api.FailurePatchNotSaved, err)
	}
	storesCommits := j.task.Kind != api.KindAnalyze
	commits, err := j.sandbox.Commits()
	switch {
	// 提交在却读不出来时，同样没有存下来，不能当作没有提交。
	case err != nil && storesCommits:
		reportUnsaved(api.FailureCommitsNotStored, err)
	case commits != nil:
		for _, title := range commits.Titles[:min(len(commits.Titles), api.MaxCommits)] {
			result.Commits = append(result.Commits, r.codingAgent.Redact(title))
		}
		result.DiffStat = api.DiffStat(commits.DiffStat)
		// 分析任务不应该有提交。
		// 有的话只报上提交的标题和改动统计，由主程序在通知里注明，不把它们存进裸仓库。
		if !storesCommits {
			break
		}
		storing, cancel := context.WithTimeout(ctx, storeTimeout)
		defer cancel()
		if err := j.sandbox.StoreCommits(storing, r.bareRepo(j.task.Target)); err != nil {
			reportUnsaved(api.FailureCommitsNotStored, err)
		} else {
			result.Branch = "task/" + name
		}
	}
	if j.task.Kind == api.KindWebsite && result.Status == api.StatusSucceeded {
		if failure := j.publishWebsite(ctx); failure != "" {
			result.Status = api.StatusFailed
			result.Failures = append(result.Failures, api.Failure{Kind: api.FailureNotPublished, Detail: failure})
		}
	}
	if !keep {
		j.removeOutDir(ctx)
	}
}

func (j *job) publishWebsite(ctx context.Context) (failure string) {
	site, source, err := j.sandbox.Website()
	switch {
	case err != nil:
		j.log.WarnContext(ctx, "读不出构建好的网页", "error", err)
		return err.Error()
	case len(site) == 0:
		return "没有构建出 dist/index.html"
	case len(source) == 0:
		return "源代码没有提交"
	}
	ctx, cancel := context.WithTimeout(ctx, publishPatience)
	defer cancel()
	for {
		failure, err := j.r.mainProgram.PublishWebsite(ctx, j.task.ID, api.WebsiteRequest{Site: site, Source: source})
		if err == nil {
			return failure
		}
		j.warn(ctx, "交网页失败", err)
		if refused(err) {
			return "主程序没有接受网页"
		}
		select {
		case <-ctx.Done():
			return "多次重试后主程序或网页托管服务仍不可用"
		case <-time.After(retryEvery):
		}
	}
}

func (j *job) removeOutDir(ctx context.Context) {
	if err := rmtree.Remove(j.r.outDir(j.task.ID)); err != nil {
		j.log.WarnContext(ctx, "删除任务的输出目录失败", "error", err)
	}
}

type tail struct {
	redact func(string) string
	text   string
}

// 先换掉凭证再切，否则切在凭证中间时，剩下的半截认不出来。
func (t *tail) add(p []byte) {
	t.text = t.redact(t.text + string(p))
	if over := len(t.text) - stderrTail; over > 0 {
		t.text = t.text[over:]
	}
}

func (t *tail) String() string {
	return strings.ToValidUTF8(t.text, "")
}
