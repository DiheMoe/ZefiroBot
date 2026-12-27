package web

import "time"

type Skill struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Enabled     bool      `json:"enabled"`
	FileCount   int       `json:"file_count"`
	Hash        string    `json:"hash"`
	SavedBy     string    `json:"saved_by"`
	SavedAt     time.Time `json:"saved_at"`
}

type Skills struct {
	Skills       []Skill `json:"skills"`
	CatalogChars int     `json:"catalog_chars"`
	CatalogLimit int     `json:"catalog_limit"`
}

type SkillFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Incomplete 表示正文提到了 scripts/，机器人不能运行技能附带的脚本，所以这个技能可能不完整。
type SkillDetail struct {
	Skill      Skill       `json:"skill"`
	SkillMD    string      `json:"skill_md"`
	Files      []SkillFile `json:"files"`
	Incomplete bool        `json:"incomplete"`
}

const (
	MaxSkillZipBytes  = 8 << 20
	MaxSkillFileBytes = 256 << 10
)

// SkillMD 和 Zip 恰好给一项，都是文件原样的字节的 base64。
// 浏览器不解码文字，这样不是 UTF-8 的 SKILL.md 由主程序拒收，不会变成乱码存下。
// 只给 SkillMD 时，已有的同名技能保留原来的别的文件。
// Replaces 是打开已有的技能时看到的 Hash，新建时为空，和现在的 Hash 对不上时是 409，这样不会盖掉别人刚保存的内容。
type SkillSubmission struct {
	SkillMD  []byte `json:"skill_md" tstype:"string"`
	Zip      []byte `json:"zip" tstype:"string"`
	Replaces string `json:"replaces"`
}

// SkippedFiles 是 zip 包里没有收下的文件数，这些文件是脚本、符号链接和不是 UTF-8 文本的文件。
type SavedSkill struct {
	Skill        Skill `json:"skill"`
	SkippedFiles int   `json:"skipped_files"`
}

type SkillSwitch struct {
	Enabled *bool `json:"enabled" tstype:"boolean,required"`
}
