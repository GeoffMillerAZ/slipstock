package project

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"

	"github.com/geoffmilleraz/slipstock/internal/git"
)

var errBinary = errors.New("the file is not text")

// mergeFiles puts the change from base to next into current. It returns the number of places where both
// sides changed the same lines. Those places have conflict marks.
func mergeFiles(current, base, next []byte, label string) ([]byte, int, error) {
	for _, data := range [][]byte{current, base, next} {
		if bytes.IndexByte(data, 0) >= 0 {
			return nil, 0, errBinary
		}
	}
	dir, err := os.MkdirTemp("", "slipstock-merge-")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(dir)
	for name, data := range map[string][]byte{"current": current, "base": base, "next": next} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			return nil, 0, err
		}
	}
	out, err := git.Plain(dir, nil, "merge-file", "-p", "-q", "-L", "this project", "-L", "before", "-L", label, "current", "base", "next")
	var failure *git.Failure
	if errors.As(err, &failure) && failure.Code > 0 && failure.Code < 128 {
		return out, failure.Code, nil
	}
	if err != nil {
		return nil, 0, err
	}
	return out, 0, nil
}
