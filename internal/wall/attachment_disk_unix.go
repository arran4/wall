//go:build linux || darwin

package wall

import (
	"fmt"
	"math"
	"syscall"
)

func diskAvailable(path string) (string, int64, error) {
	var status syscall.Statfs_t
	if e := syscall.Statfs(path, &status); e != nil {
		return "", 0, e
	}
	var info syscall.Stat_t
	if e := syscall.Stat(path, &info); e != nil {
		return "", 0, e
	}
	// Bavail reports blocks accessible to the current unprivileged process.
	bsize, blocks := uint64(status.Bsize), uint64(status.Bavail)
	if bsize == 0 {
		return "", 0, errAttachmentDisk
	}
	free := int64(math.MaxInt64)
	if blocks <= math.MaxInt64/bsize {
		free = int64(blocks * bsize)
	}
	return fmt.Sprint(info.Dev), free, nil
}
