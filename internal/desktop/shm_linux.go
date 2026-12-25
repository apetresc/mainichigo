package desktop

import (
	"os"

	"golang.org/x/sys/unix"
)

// shmFile returns an anonymous file of the given size to share pixels through.
func shmFile(size int) (*os.File, error) {
	fd, err := unix.MemfdCreate("mainichigo", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "mainichigo")
	// Reserve the memory now: running out later would be a fatal signal
	// rather than an error.
	if err := unix.Fallocate(fd, 0, 0, int64(size)); err != nil {
		if err := f.Truncate(int64(size)); err != nil {
			f.Close()
			return nil, err
		}
	}
	return f, nil
}
