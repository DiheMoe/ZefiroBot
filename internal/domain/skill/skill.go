package skill

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/frontmatter"
	"github.com/DiheMoe/ZefiroBot/internal/lib/hiddenchar"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
)

// MaxCatalogRunes 限制启用的技能的名字和描述合计多长，因为每一段的开头都要把它们发给模型。
const (
	MaxFileBytes    = 256 << 10
	MaxSkillBytes   = 8 << 20
	MaxFiles        = 256
	MaxCatalogRunes = 8000
	maxNameRunes    = 64
	maxDescription  = 1024
	maxPathBytes    = 255
)

const SkillMD = "SKILL.md"

var (
	ErrFrontmatter   = refusal.New(refusal.Invalid, "SKILL.md 的 frontmatter 格式有误")
	ErrName          = refusal.New(refusal.Invalid, "name 只能包含小写字母、数字和连字符，不能以连字符开头或结尾，不能有连续的连字符，最长 64 个字符")
	ErrDescription   = refusal.New(refusal.Invalid, "description 必须是 1 到 1024 个字符，不能包含 < 和 >")
	ErrPath          = refusal.New(refusal.Invalid, "文件路径不合法")
	ErrDuplicatePath = refusal.New(refusal.Invalid, "文件路径重复")
	ErrNotText       = refusal.New(refusal.Invalid, "文件必须是 UTF-8 文本")
	ErrHiddenChar    = refusal.New(refusal.Invalid, "文件包含不可见字符，例如零宽字符、文字方向控制字符和 TAG 字符")
	ErrFileTooLarge  = refusal.New(refusal.Invalid, fmt.Sprintf("单个文件最大 %d KiB", MaxFileBytes>>10))
	ErrSkillTooLarge = refusal.New(refusal.Invalid, fmt.Sprintf("单个技能的文件合计最大 %d MiB", MaxSkillBytes>>20))
	ErrTooManyFiles  = refusal.New(refusal.Invalid, fmt.Sprintf("单个技能最多 %d 个文件", MaxFiles))
	ErrCatalogFull   = refusal.New(refusal.Invalid, fmt.Sprintf("已启用技能的名称和描述合计不能超过 %d 个字符", MaxCatalogRunes))
)

var namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

type File struct {
	Path    string
	Content string
}

type Version struct {
	Name        string
	Description string
	SkillMD     string
	Files       []File
	Hash        string
}

type Skill struct {
	Name        string
	Description string
	SkillMD     string
	Paths       []string
	Hash        string
	Enabled     bool
	SavedBy     string
	SavedAt     time.Time
}

type Summary struct {
	Name        string
	Description string
	Hash        string
}

func (s Skill) Summary() Summary {
	return Summary{Name: s.Name, Description: s.Description, Hash: s.Hash}
}

func checkName(name string) error {
	if utf8.RuneCountInString(name) > maxNameRunes || !namePattern.MatchString(name) {
		return ErrName
	}
	return nil
}

// 超级用户在网页上看到的文字要和模型读到的一样，所以有看不见的字符时拒收，不悄悄去掉。
func NewVersion(skillMD string, files []File) (Version, error) {
	skillMD = normalize(skillMD)
	files = slices.Clone(files)
	if err := checkFile(SkillMD, skillMD); err != nil {
		return Version{}, err
	}
	size, seen := len(skillMD), map[string]bool{}
	for i, f := range files {
		if err := checkPath(f.Path); err != nil {
			return Version{}, err
		}
		if seen[f.Path] {
			return Version{}, fmt.Errorf("%w：%s", ErrDuplicatePath, f.Path)
		}
		seen[f.Path] = true
		files[i].Content = normalize(f.Content)
		if err := checkFile(f.Path, files[i].Content); err != nil {
			return Version{}, err
		}
		size += len(files[i].Content)
	}
	switch {
	case size > MaxSkillBytes:
		return Version{}, ErrSkillTooLarge
	case len(files)+1 > MaxFiles:
		return Version{}, ErrTooManyFiles
	}
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	v := Version{SkillMD: skillMD, Files: files, Hash: hash(skillMD, files)}
	var err error
	v.Name, v.Description, err = standardFields(skillMD)
	return v, err
}

func normalize(text string) string {
	return strings.ReplaceAll(strings.TrimPrefix(text, "\uFEFF"), "\r\n", "\n")
}

func checkFile(path, content string) error {
	if len(content) > MaxFileBytes {
		return fmt.Errorf("%w：%s", ErrFileTooLarge, path)
	}
	line := 1
	for rest := content; rest != ""; {
		r, size := utf8.DecodeRuneInString(rest)
		switch {
		case r == 0:
			return fmt.Errorf("%w：%s 第 %d 行包含 NUL 字符", ErrNotText, path, line)
		case r == utf8.RuneError && size == 1:
			return fmt.Errorf("%w：%s 第 %d 行不是 UTF-8，请另存为 UTF-8 后重试", ErrNotText, path, line)
		case hiddenchar.Is(r):
			return fmt.Errorf("%w：%s 第 %d 行包含 U+%04X，请删除后重试", ErrHiddenChar, path, line, r)
		case r == '\n':
			line++
		}
		rest = rest[size:]
	}
	return nil
}

func standardFields(skillMD string) (name, description string, err error) {
	fields, err := frontmatter.Parse(skillMD)
	if err != nil {
		return "", "", fmt.Errorf("%w：%w", ErrFrontmatter, err)
	}
	name, ok := fields["name"].(string)
	if !ok && fields["name"] != nil {
		return "", "", fmt.Errorf("%w，name 的值不是字符串，数字和布尔值需要加引号", ErrName)
	}
	if err := checkEscaped("name", name); err != nil {
		return "", "", err
	}
	if err := checkName(name); err != nil {
		return "", "", err
	}
	description, ok = fields["description"].(string)
	if !ok && fields["description"] != nil {
		return "", "", fmt.Errorf("%w，description 的值不是字符串，数字、日期和布尔值需要加引号", ErrDescription)
	}
	if err := checkEscaped("description", description); err != nil {
		return "", "", err
	}
	if collapseSpacesAndControls(description) == "" || utf8.RuneCountInString(description) > maxDescription || strings.ContainsAny(description, "<>") {
		return "", "", ErrDescription
	}
	return name, collapseSpacesAndControls(description), nil
}

// checkFile 查的是原文，YAML 双引号里的 \u200b 和 \U000E0041 这类转义在原文里是普通的字母，解析以后才变成看不见的字符。
func checkEscaped(field, value string) error {
	if r, ok := firstHidden(value); ok {
		return fmt.Errorf("%w：frontmatter 的 %s 包含转义的 U+%04X，请删除后重试", ErrHiddenChar, field, r)
	}
	return nil
}

func firstHidden(s string) (rune, bool) {
	i := strings.IndexFunc(s, hiddenchar.Is)
	if i < 0 {
		return 0, false
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r, true
}

// 描述在目录里占一行，而块标量写的描述带着换行。
func collapseSpacesAndControls(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
}

// 路径是 read_skill 的参数，也是网页上显示的名字，所以只收规整的相对路径。
func checkPath(p string) error {
	if r, ok := firstHidden(p); ok {
		return fmt.Errorf("%w：路径 %q 包含 U+%04X", ErrHiddenChar, p, r)
	}
	if p == "" || p == SkillMD || len(p) > maxPathBytes || !utf8.ValidString(p) ||
		strings.ContainsFunc(p, func(r rune) bool { return unicode.IsControl(r) || r == '\\' }) {
		return fmt.Errorf("%w：%s", ErrPath, p)
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("%w：%s", ErrPath, p)
		}
	}
	return nil
}

// NewVersion 拒收了带 NUL 的路径和内容，所以用它分隔不会有歧义。
func hash(skillMD string, files []File) string {
	h := sha256.New()
	for _, f := range append([]File{{Path: SkillMD, Content: skillMD}}, files...) {
		h.Write([]byte(f.Path + "\x00" + f.Content + "\x00"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// skillMD 必须是 NewVersion 校验过的，否则正文是空的。
func Body(skillMD string) string {
	_, body, _ := frontmatter.Split(skillMD)
	return strings.TrimLeft(body, "\n")
}

// 机器人不能运行技能附带的脚本，正文提到 scripts/ 的技能可能只有一部分能用。
func MayBeIncomplete(skillMD string) bool {
	return strings.Contains(Body(skillMD), "scripts/")
}

func CatalogRunes(skills []Summary) int {
	n := 0
	for _, s := range skills {
		n += utf8.RuneCountInString(s.Name) + utf8.RuneCountInString(s.Description)
	}
	return n
}

func CheckCatalog(enabled []Summary) error {
	if n := CatalogRunes(enabled); n > MaxCatalogRunes {
		return fmt.Errorf("%w，更改后为 %d 个字符，请先停用部分技能或缩短描述", ErrCatalogFull, n)
	}
	return nil
}
