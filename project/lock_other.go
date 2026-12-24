//go:build !unix

package project

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

var errBusy = errors.New("another slipstock command is running")

func flush(file *os.File) error { return file.Sync() }

// lockFolder reserves the folder with a file. A file that is older than ten minutes was left by a program
// that was stopped.
func lockFolder(dir string) (release func(), err error) {
	name := filepath.Join(dir, ".slipstock-busy")
	if info, err := os.Stat(name); err == nil && time.Since(info.ModTime()) > 10*time.Minute {
		_ = os.Remove(name)
	}
	file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil, errBusy
	}
	if err != nil {
		return nil, err
	}
	file.Close()
	return func() { _ = os.Remove(name) }, nil
}
