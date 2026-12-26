//go:build !unix

package engine

import "os"

// fileInode 在非 Unix 平台上返回零值，由路径与文件长度变化兜底检测轮转。
func fileInode(_ os.FileInfo) (uint64, uint64) {
	return 0, 0
}
