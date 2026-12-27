package imagefit

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"

	"github.com/DiheMoe/ZefiroBot/internal/lib/selfexec"
)

const Command = "fit-image"

// 实测这个上限能处理 1200 万像素的渐进式 JPEG 和 4900 万像素的普通 JPEG，峰值分别约 120 MiB 和 115 MiB。
// 4900 万像素的 PNG 和渐进式 JPEG 解码时一开始就要两三百 MiB 以上，子进程马上失败，这张图按读不了处理。
const childMemory = 256 << 20

// 返回的错误里不能有图片的内容，因为它会写到标准错误，父进程把它放进自己的错误里。
func Run(args []string) error {
	return run(args, childMemory)
}

func run(args []string, memory uint64) error {
	if err := selfexec.Limit(memory); err != nil {
		return err
	}
	if len(args) != 1 {
		return errors.New("fit-image 只接受一个参数，就是长边的上限")
	}
	maxSide, err := strconv.Atoi(args[0])
	if err != nil || maxSide <= 0 {
		return errors.New("长边的上限不是正整数")
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	result, err := fit(data, maxSide)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		return err
	}
	_, err = os.Stdout.Write(result.Data)
	return err
}
