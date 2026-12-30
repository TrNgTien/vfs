//go:build !linux && !darwin

package index

import "io/fs"

// changeID is not available here, so the content of every file is compared.
func changeID(fs.FileInfo) (ctime, inode int64) { return 0, 0 }
