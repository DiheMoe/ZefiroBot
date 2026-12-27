package main

import (
	"os"
	// 时钟工具按时区名换算时间，程序自带时区数据，就不依赖容器里装没装时区数据。
	_ "time/tzdata"

	"github.com/DiheMoe/ZefiroBot/internal/bootstrap"
)

func main() {
	os.Exit(bootstrap.Main(os.Args[1:]))
}
