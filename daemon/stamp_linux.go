package daemon

import "syscall"

// StampOf stats path without following a final symlink.
func StampOf(path string) Stamp {
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil {
		return Stamp{Path: path}
	}
	return Stamp{Path: path, Exists: true, Dev: st.Dev, Ino: st.Ino, Size: st.Size, Mtime: st.Mtim.Nano(), Mode: st.Mode}
}
