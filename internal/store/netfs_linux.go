package store

import "syscall"

// OnNetworkShare reports whether dir is on a network file system, where
// SQLite's locking cannot be trusted.
func OnNetworkShare(dir string) bool {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return false
	}
	switch uint32(st.Type) {
	case 0x6969, 0xff534d42, 0xfe534d42, 0x517b, 0x01021997, 0x00c36400: // NFS, CIFS, SMB2, SMB, 9P, Ceph
		return true
	}
	return false
}
