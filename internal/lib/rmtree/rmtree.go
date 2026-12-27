package rmtree

import (
	"io/fs"
	"os"
	"path/filepath"
)

// 编码代理能把目录改成没有权限，Go 的模块缓存里的目录也都是只读的，不先加上权限，os.RemoveAll 就删不掉里面的东西。
// filepath.WalkDir 不跟随链接，os.Chmod 只用在它走到的目录上，所以链接指向的地方不受影响。
// 调用时不能有进程还在改 dir，否则它能在两步之间把目录换成链接。
func Remove(dir string) error {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			_ = os.Chmod(path, info.Mode().Perm()|0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}
