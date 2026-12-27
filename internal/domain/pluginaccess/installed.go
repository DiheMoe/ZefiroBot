package pluginaccess

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// 标识同时是目录名、Go 的包名和数据库 schema 名，所以只用小写字母和数字。
var idPattern = regexp.MustCompile(`^[a-z][a-z0-9]{0,29}$`)

// PlatformID 是平台的 schema，也是平台自己的定时工作认领时用的名字，所以插件的标识不能是它。
const PlatformID = "platform"

type Installed struct {
	plugins  []plugin.Descriptor
	byKey    map[string]plugin.Descriptor
	commands map[string]bool
}

func NewInstalled(descs []plugin.Descriptor, commands []string) *Installed {
	in := &Installed{byKey: make(map[string]plugin.Descriptor), commands: make(map[string]bool)}
	for _, name := range commands {
		in.commands[name] = true
	}
	for _, d := range descs {
		if err := check(d); err != nil {
			panic(fmt.Sprintf("插件 %q 的描述不合法：%v", d.ID, err))
		}
		for _, key := range []string{d.ID, d.Name} {
			if _, dup := in.byKey[key]; dup {
				panic(fmt.Sprintf("插件的标识或显示名称 %q 重复", key))
			}
			in.byKey[key] = d
		}
		in.plugins = append(in.plugins, d)
	}
	return in
}

func check(d plugin.Descriptor) error {
	switch {
	case !idPattern.MatchString(d.ID):
		return errors.New("标识只能用小写字母和数字，以字母开头，最长 30 个字符")
	case d.ID == PlatformID:
		return errors.New("标识是保留名")
	case d.Name == "" || strings.ContainsFunc(d.Name, unicode.IsSpace):
		return errors.New("显示名称不能为空，也不能含有空白")
	case d.Summary == "":
		return errors.New("缺少一句话说明")
	case d.Help == "":
		return errors.New("缺少帮助文档")
	case len(d.Workspaces) == 0:
		return errors.New("没有写能用在哪几种工作区里")
	case d.SwitchPermission == plugin.Everyone:
		return errors.New("开关权限不能是所有人")
	}
	return nil
}

func (in *Installed) Lookup(nameOrID string) (plugin.Descriptor, bool) {
	d, ok := in.byKey[strings.TrimSpace(nameOrID)]
	return d, ok
}

// 技能和 MCP 服务的名字不能和插件、命令重名，Agent 和用户按名字区分它们。
func (in *Installed) Taken(name string) bool {
	_, plugin := in.Lookup(name)
	return plugin || in.commands[name]
}

func (in *Installed) All() []plugin.Descriptor {
	return slices.Clone(in.plugins)
}
