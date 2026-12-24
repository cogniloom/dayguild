//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package core

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// The in-memory projection is single-process. Lock the database inode itself so
// another Strata instance, including a hard-link alias, cannot serve stale policy.
// SQLite byte-range locks alone do not protect our in-memory projection.
func lockStore(path string) (*os.File, error) {
	if path == ":memory:" {
		return nil, nil
	}
	fd, e := syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	file := os.NewFile(uintptr(fd), path)
	info, e := file.Stat()
	if e != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, fmt.Errorf("the tenant database must be a regular file")
	}
	// Darwin flock and SQLite byte-range locks conflict on the same inode.
	// Lock a private, stable inode-named sidecar instead; aliases still contend.
	if runtime.GOOS == "darwin" {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			file.Close()
			return nil, fmt.Errorf("database inode unavailable")
		}
		dir := filepath.Join("/tmp", fmt.Sprintf("strata-store-locks-%d", os.Getuid()))
		if e = os.Mkdir(dir, 0700); e != nil && !os.IsExist(e) {
			file.Close()
			return nil, e
		}
		d, e := os.Lstat(dir)
		if e != nil || !d.IsDir() || d.Mode().Perm()&0077 != 0 {
			file.Close()
			return nil, fmt.Errorf("unsafe tenant lock directory")
		}
		ds, ok := d.Sys().(*syscall.Stat_t)
		if !ok || int(ds.Uid) != os.Getuid() {
			file.Close()
			return nil, fmt.Errorf("unowned tenant lock directory")
		}
		lockPath := filepath.Join(dir, fmt.Sprintf("%d-%d.lock", stat.Dev, stat.Ino))
		lockFD, err := syscall.Open(lockPath, syscall.O_RDWR|syscall.O_CREAT|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0600)
		file.Close()
		if err != nil {
			return nil, err
		}
		fd = lockFD
		file = os.NewFile(uintptr(fd), lockPath)
	}
	if e = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		file.Close()
		return nil, fmt.Errorf("tenant database is already open by another Strata process (or exclusive locking is unavailable)")
	}
	return file, nil
}
