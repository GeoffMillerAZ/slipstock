//go:build unix

package project

import (
	"errors"
	"os"
	"syscall"
)

var errBusy = errors.New("another slipstock command is running")

// flush hands a file to the disk. On a Mac, File.Sync also waits until the disk has emptied its own memory, which
// takes seconds for a few hundred files.
func flush(file *os.File) error { return syscall.Fsync(int(file.Fd())) }

// lockFolder reserves the folder itself, so there is no lock file to clean up. The system releases it when
// the program ends for any reason.
func lockFolder(dir string) (release func(), err error) {
	folder, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(folder.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		folder.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errBusy
		}
		return nil, err
	}
	return func() { folder.Close() }, nil
}
