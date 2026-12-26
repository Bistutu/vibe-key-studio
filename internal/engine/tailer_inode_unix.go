//go:build unix

package engine

import (
	"os"
	"syscall"
)

// fileInode 在 Unix 系统上提取文件的设备号与 inode，用于检测日志文件轮转。
func fileInode(info os.FileInfo) (uint64, uint64) {
	// Step 1: 从 Stat_t 提取 Dev 与 Ino，缺失时返回零值。
	if info == nil {
		return 0, 0
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return uint64(st.Dev), st.Ino
	}
	return 0, 0
}
