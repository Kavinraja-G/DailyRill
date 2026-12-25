package store

import "syscall"

// OnNetworkShare reports whether dir is on a network file system, where
// SQLite's locking cannot be trusted.
func OnNetworkShare(dir string) bool {
	var st syscall.Statfs_t
	const mntLocal = 0x1000
	return syscall.Statfs(dir, &st) == nil && st.Flags&mntLocal == 0
}
