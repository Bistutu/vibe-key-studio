//go:build unix

package engine

import (
	"os"
	"syscall"
)

func fileInode(info os.FileInfo) (uint64, uint64) {
	if info == nil {
		return 0, 0
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return uint64(st.Dev), st.Ino
	}
	return 0, 0
}
