package index

import (
	"io/fs"
	"syscall"
)

// changeID returns the change time and inode of a file. They reveal a file
// that was replaced by one with the same size and modification time.
func changeID(info fs.FileInfo) (ctime, inode int64) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ctimespec.Nano(), int64(st.Ino)
	}
	return 0, 0
}
