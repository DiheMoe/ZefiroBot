//go:build race

package script_test

// 竞态检测器自己要映射很多内存，用真实的上限子进程启动不了。
const childMemory = 1 << 50
