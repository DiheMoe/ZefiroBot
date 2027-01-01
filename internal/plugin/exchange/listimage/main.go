// 重新生成“汇率 列表”的图片，改了货币表以后在仓库根目录运行：
//
//	go run ./internal/plugin/exchange/listimage
//
// 要装好 Node.js、Playwright 和它的 Chromium，还要有 Noto Sans CJK SC 字体。
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange"
)

const (
	dir    = "internal/plugin/exchange"
	output = dir + "/list.png"
	script = dir + "/listimage/render.cjs"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	tmp, err := os.MkdirTemp("", "exchange-list")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	page := filepath.Join(tmp, "list.html")
	if err := os.WriteFile(page, []byte(exchange.ListPage()), 0o600); err != nil {
		return err
	}
	cmd := exec.Command("node", script, page, output)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("运行 %s：%w", script, err)
	}
	return nil
}
