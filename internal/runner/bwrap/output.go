package bwrap

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/DiheMoe/ZefiroBot/internal/runner"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const (
	maxCommitsFile  = 64 << 10
	maxDiffStatFile = 16 << 20
	maxPatchFile    = 64 << 20
	maxBundleFile   = 2 << 30
)

var (
	errNotPlainFile = errors.New("不是普通文件")
	errTooLarge     = errors.New("超过了大小上限")
	errNotNumstat   = errors.New("不是 git 的 numstat 格式")
)

// 输出目录里的文件是编码代理所在的沙箱写的，可能被换成指向 Runner 读得到的别的文件的链接，也可能是一个读不完的管道。
// 所以打开时不跟随链接、不等管道的另一头，只接受不超过 limit 字节的普通文件。
func openPlain(path string, limit int64) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return checkPlain(f, limit)
}

func checkPlain(f *os.File, limit int64) (*os.File, error) {
	info, err := f.Stat()
	switch {
	case err != nil:
	case !info.Mode().IsRegular():
		err = errNotPlainFile
	case info.Size() > limit:
		err = fmt.Errorf("%w，有 %d 字节", errTooLarge, info.Size())
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func readPlain(path string, limit int64) (string, error) {
	f, err := openPlain(path, limit)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (b *sandbox) bundle() string {
	return filepath.Join(b.spec.Out, "result.bundle")
}

// 标题和改动统计读不出来不影响提交本身，所以只记日志。
func (b *sandbox) Commits() (*runner.Commits, error) {
	f, err := openPlain(b.bundle(), maxBundleFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = f.Close()
	titles, err := readPlain(filepath.Join(b.spec.Out, "commits.txt"), maxCommitsFile)
	if err != nil {
		b.s.log.Warn("提交的标题没能读出来", "task", b.name, "error", err)
	}
	diffStat, err := readDiffStat(filepath.Join(b.spec.Out, "diffstat.txt"))
	if err != nil {
		b.s.log.Warn("改动统计没能读出来", "task", b.name, "error", err)
	}
	commits := &runner.Commits{DiffStat: diffStat}
	for title := range strings.SplitSeq(titles, "\n") {
		if title = strings.TrimSpace(title); title != "" {
			commits.Titles = append(commits.Titles, title)
		}
	}
	return commits, nil
}

// 有一行不合格式就整个不要，因为加出来的数不可信。
func readDiffStat(path string) (runner.DiffStat, error) {
	numstat, err := readPlain(path, maxDiffStatFile)
	if err != nil {
		return runner.DiffStat{}, err
	}
	var stat runner.DiffStat
	for line := range strings.Lines(numstat) {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 {
			return runner.DiffStat{}, errNotNumstat
		}
		added, addedErr := lineCount(fields[0])
		deleted, deletedErr := lineCount(fields[1])
		if addedErr != nil || deletedErr != nil {
			return runner.DiffStat{}, errNotNumstat
		}
		stat.Files++
		stat.Added += added
		stat.Deleted += deleted
	}
	return stat, nil
}

// 二进制文件的行数 git 写成连字符。
// 每个数最多 32 位，文件的大小又有上限，所以加起来不会溢出。
func lineCount(field string) (int, error) {
	if field == "-" {
		return 0, nil
	}
	n, err := strconv.ParseUint(field, 10, 32)
	return int(n), err
}

// SavePatch 抄的是内容，不是改名，这样留下来的一定是一个普通文件。
// 沙箱留下的不是普通文件时当作没有改动，因为那是编码代理自己弄坏的，不是 Runner 没存下来。
func (b *sandbox) SavePatch(path string) (bool, error) {
	src, err := openPlain(filepath.Join(b.spec.Out, "uncommitted.patch"), maxPatchFile)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ELOOP) || errors.Is(err, errNotPlainFile) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = src.Close() }()
	if info, err := src.Stat(); err != nil || info.Size() == 0 {
		return false, err
	}
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return false, err
	}
	_, err = io.Copy(dst, io.LimitReader(src, maxPatchFile))
	// Runner 随后会删掉输出目录里的原件，不先落盘的话断电时可能只剩半截补丁。
	if err = errors.Join(err, dst.Sync(), dst.Close()); err != nil {
		_ = os.Remove(path)
		return false, err
	}
	return true, nil
}

func (b *sandbox) Site() ([]byte, error) {
	site, err := readPlain(filepath.Join(b.spec.Out, "site.zip"), api.MaxSiteBytes)
	return []byte(site), err
}

func (b *sandbox) Source() ([]byte, error) {
	source, err := readPlain(filepath.Join(b.spec.Out, "source.zip"), api.MaxSourceBytes)
	if err != nil {
		return nil, fmt.Errorf("源代码：%w", err)
	}
	return []byte(source), nil
}

const filesDir = "files"

// 沙箱能改整个工作目录，filesDir 和里面的文件都可能换成指向 Runner 读得到的别的文件的链接，所以经由 os.Root 打开，它不跟随指到工作目录外面的链接。
func (b *sandbox) openFile(name string, flag int) (*os.File, error) {
	root, err := os.OpenRoot(b.spec.WorkDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|flag, 0)
}

func (b *sandbox) Files(limit int) ([]string, error) {
	dir, err := b.openFile(filesDir, syscall.O_DIRECTORY)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(limit)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	slices.Sort(names)
	return names, nil
}

func (b *sandbox) File(name string) ([]byte, error) {
	f, err := b.openFile(filepath.Join(filesDir, name), 0)
	if err != nil {
		return nil, err
	}
	if f, err = checkPlain(f, api.MaxFileBytes); err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}
