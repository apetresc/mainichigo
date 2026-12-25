//go:build unix && !darwin && !linux

package desktop

import "os"

// shmFile returns an unlinked file of the given size to share pixels through.
func shmFile(size int) (*os.File, error) {
	f, err := os.CreateTemp(os.Getenv("XDG_RUNTIME_DIR"), "mainichigo-*")
	if err != nil {
		return nil, err
	}
	os.Remove(f.Name())
	if err := f.Truncate(int64(size)); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
