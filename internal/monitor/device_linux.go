package monitor

import (
	"fmt"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// The mount source may be an inaccessible /dev/mapper alias inside Docker.
// Resolve the output filesystem's actual device number through read-only sysfs.
func backingDevice(path string) string {
	var stat unix.Stat_t
	if unix.Stat(path, &stat) != nil {
		return ""
	}
	path = fmt.Sprintf("/sys/dev/block/%d:%d", unix.Major(uint64(stat.Dev)), unix.Minor(uint64(stat.Dev)))
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	return filepath.Base(resolved)
}
