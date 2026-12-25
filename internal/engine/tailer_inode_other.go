//go:build !unix

package engine

import "os"

func fileInode(_ os.FileInfo) (uint64, uint64) {
	return 0, 0
}
