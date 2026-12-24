package main

import (
	"os"
	"syscall"
)

func privateRuntime(token os.FileInfo) bool {
	st, ok := token.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 {
		return false
	}
	info, err := os.Lstat("/run/dayguild")
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0711 {
		return false
	}
	var fs syscall.Statfs_t
	return syscall.Statfs("/run/dayguild", &fs) == nil && fs.Type == 0x01021994 // TMPFS_MAGIC
}
