package skill

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
)

const (
	MaxZipBytes = 8 << 20
	// 每个条目最多解压 MaxFileBytes 再多一个字节，条目数限制了一个 zip 包最多解压多少。
	maxZipEntries = 1024
)

var (
	ErrZip         = refusal.New(refusal.Invalid, "不是有效的 zip 包")
	ErrZipTooLarge = refusal.New(refusal.Invalid, fmt.Sprintf("zip 包最大 %d MiB", MaxZipBytes>>20))
	ErrZipEntries  = refusal.New(refusal.Invalid, fmt.Sprintf("zip 包最多 %d 个条目", maxZipEntries))
	ErrEntryName   = refusal.New(refusal.Invalid, "zip 包中有文件名不是 UTF-8，请更换压缩工具，或将文件名改为英文后重新打包")
	ErrNoSkillMD   = refusal.New(refusal.Invalid, "zip 包的根目录或唯一的顶层目录中没有 SKILL.md")
	ErrDirName     = refusal.New(refusal.Invalid, "zip 包中的目录名必须与 name 相同")
)

type Unpacked struct {
	SkillMD string
	Files   []File
	Skipped int
	Dir     string
}

type entry struct {
	file *zip.File
	name string
}

func ReadZip(data []byte) (Unpacked, error) {
	if len(data) > MaxZipBytes {
		return Unpacked{}, ErrZipTooLarge
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Unpacked{}, ErrZip
	}
	if len(zr.File) > maxZipEntries {
		return Unpacked{}, ErrZipEntries
	}
	entries, err := entriesOf(zr.File)
	if err != nil {
		return Unpacked{}, err
	}
	dir, err := skillDir(entries)
	if err != nil {
		return Unpacked{}, err
	}
	u := Unpacked{Dir: dir}
	found, size, seen := false, 0, map[string]bool{}
	for _, e := range entries {
		name := e.name
		if dir != "" {
			name = strings.TrimPrefix(name, dir+"/")
		}
		if name != SkillMD {
			if err := checkPath(name); err != nil {
				return Unpacked{}, err
			}
		}
		if seen[name] {
			return Unpacked{}, fmt.Errorf("%w：%s", ErrDuplicatePath, name)
		}
		seen[name] = true
		switch {
		case !e.file.Mode().IsRegular(), strings.HasPrefix(name, "scripts/"):
			u.Skipped++
			continue
		}
		content, err := readEntry(e.file)
		if err != nil {
			return Unpacked{}, err
		}
		// 不是文字的 SKILL.md 不跳过，留给 NewVersion 拒收，它的报错写着是第几行。
		switch {
		case name != SkillMD && !isText(content):
			u.Skipped++
			continue
		case len(content) > MaxFileBytes:
			return Unpacked{}, fmt.Errorf("%w：%s", ErrFileTooLarge, name)
		}
		size += len(content)
		if size > MaxSkillBytes {
			return Unpacked{}, ErrSkillTooLarge
		}
		if name == SkillMD {
			u.SkillMD, found = string(content), true
		} else {
			u.Files = append(u.Files, File{Path: name, Content: string(content)})
		}
	}
	if !found {
		return Unpacked{}, ErrNoSkillMD
	}
	return u, nil
}

// 旧版 Windows 的压缩工具用反斜杠分隔目录，有的工具在条目名前面加 ./，它们和正斜杠、没有 ./ 的写法是同一个文件。
// macOS 打包时加上的 __MACOSX/、.DS_Store 和 ._ 开头的文件不是技能的一部分，留着的话 SKILL.md 就不在唯一的一层目录里了。
func entriesOf(files []*zip.File) ([]entry, error) {
	var entries []entry
	for _, f := range files {
		if !utf8.ValidString(f.Name) {
			return nil, ErrEntryName
		}
		name := strings.TrimPrefix(strings.ReplaceAll(f.Name, `\`, "/"), "./")
		base := path.Base(name)
		if strings.HasSuffix(name, "/") || f.Mode().IsDir() || strings.HasPrefix(name, "__MACOSX/") || base == ".DS_Store" || strings.HasPrefix(base, "._") {
			continue
		}
		entries = append(entries, entry{file: f, name: name})
	}
	return entries, nil
}

func (u Unpacked) Version() (Version, error) {
	v, err := NewVersion(u.SkillMD, u.Files)
	if err == nil && u.Dir != "" && u.Dir != v.Name {
		return Version{}, fmt.Errorf("%w：目录是 %s，name 是 %s", ErrDirName, u.Dir, v.Name)
	}
	return v, err
}

func skillDir(entries []entry) (string, error) {
	if slices.ContainsFunc(entries, func(e entry) bool { return e.name == SkillMD }) {
		return "", nil
	}
	if len(entries) == 0 {
		return "", ErrNoSkillMD
	}
	dir, _, _ := strings.Cut(entries[0].name, "/")
	for _, e := range entries {
		if !strings.HasPrefix(e.name, dir+"/") {
			return "", ErrNoSkillMD
		}
	}
	if !slices.ContainsFunc(entries, func(e entry) bool { return e.name == dir+"/"+SkillMD }) {
		return "", ErrNoSkillMD
	}
	return dir, nil
}

func readEntry(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, ErrZip
	}
	defer func() { _ = rc.Close() }()
	content, err := io.ReadAll(io.LimitReader(rc, MaxFileBytes+1))
	if err != nil {
		return nil, ErrZip
	}
	return content, nil
}

// 大文件只读了开头，末尾可能是半个字符，不能因此算成不是文字。
func isText(content []byte) bool {
	if bytes.IndexByte(content, 0) >= 0 {
		return false
	}
	if len(content) > MaxFileBytes {
		for i := len(content) - 1; i >= max(0, len(content)-utf8.UTFMax); i-- {
			if utf8.RuneStart(content[i]) {
				if !utf8.FullRune(content[i:]) {
					content = content[:i]
				}
				break
			}
		}
	}
	return utf8.Valid(content)
}
