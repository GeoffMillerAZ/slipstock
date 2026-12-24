package project

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/geoffmilleraz/slipstock/verify"
)

const journalName = verify.WorkDir + "/journal.json"

// action is one step in the journal. An empty hash means that there is no file.
type action struct {
	Path string `json:"path"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

// afterStep lets a test stop the program in the middle of a change or while it is undone.
var afterStep = func(done int) {}

// begin makes sure that only one command changes the project, and reads the project again after waiting.
func (p *Project) begin(options Options) (release func(), err error) {
	if options.DryRun {
		return func() {}, p.read()
	}
	release, err = p.reserve()
	if err != nil {
		return nil, err
	}
	if err := p.read(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// reserve waits for other commands to finish and undoes one that was interrupted.
func (p *Project) reserve() (release func(), err error) {
	deadline := time.Now().Add(time.Minute)
	for {
		release, err = lockFolder(p.Root)
		if err == nil {
			break
		}
		if !errors.Is(err, errBusy) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another slipstock command has been changing %s for a minute. Wait for it or stop it, then try again", p.Root)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := p.recover(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// recover undoes a change that was interrupted.
func (p *Project) recover() error {
	info, err := os.Lstat(p.file(verify.WorkDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder. slipstock needs that name for its work, so move it away", verify.WorkDir)
	}
	root, err := os.OpenRoot(p.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := root.ReadFile(journalName)
	if errors.Is(err, fs.ErrNotExist) {
		// Without a journal, either nothing in the project was touched yet or everything was finished.
		return root.RemoveAll(verify.WorkDir)
	}
	if err != nil {
		return err
	}
	var actions []action
	if err := json.Unmarshal(data, &actions); err != nil {
		return fmt.Errorf("%s cannot be read: %w. The files from before the interrupted command are in %s/old", journalName, err, verify.WorkDir)
	}
	return p.undo(root, actions)
}

// undo puts every file back, and can itself be stopped and started again. A file that is neither the old one nor
// the new one was changed by somebody else in the meantime, and it stays.
func (p *Project) undo(root *os.Root, actions []action) error {
	for i := len(actions) - 1; i >= 0; i-- {
		a := actions[i]
		current, err := p.current(a.Path)
		if err != nil {
			return err
		}
		if sum := sumOf(current); sum == a.Old || sum != a.New {
			continue
		}
		if a.Old == "" {
			// A new file that is still in the work folder, or there again, is not what stands at this path.
			if _, err := root.Lstat(workFile("new", i)); err == nil {
				continue
			}
			if err := root.Rename(a.Path, workFile("new", i)); err != nil {
				return err
			}
			prune(root, a.Path)
		} else {
			if err := root.MkdirAll(path.Dir(a.Path), 0o755); err != nil {
				return err
			}
			if err := root.Rename(workFile("old", i), a.Path); err != nil {
				return err
			}
		}
		afterStep(i)
	}
	if err := root.Remove(journalName); err != nil {
		return err
	}
	return root.RemoveAll(verify.WorkDir)
}

func sumOf(data []byte) string {
	if data == nil {
		return ""
	}
	return verify.Hash(data)
}

func workFile(kind string, i int) string {
	return path.Join(verify.WorkDir, kind, strconv.Itoa(i))
}

// prune removes the folders that a removed file leaves empty.
func prune(root *os.Root, name string) {
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		if root.Remove(dir) != nil {
			return
		}
	}
}

// apply makes all changes or none. It first writes the new files and a copy of the old ones next to the
// project's files, then a journal, and only then moves files into place. Whatever stops it after that, the
// next command finds the journal and puts everything back.
func (p *Project) apply(changes []change) (err error) {
	if len(changes) == 0 {
		return nil
	}
	root, err := os.OpenRoot(p.Root)
	if err != nil {
		return err
	}
	defer root.Close()

	// An interrupt from the keyboard waits for the few moments that this takes.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)

	// Removals come first, so a file can take the place of one with other upper and lower case. The lock comes last.
	ordered := []change{}
	for _, c := range changes {
		if c.next == nil {
			ordered = append(ordered, c)
		}
	}
	for _, c := range changes {
		if c.next != nil {
			ordered = append(ordered, c)
		}
	}
	journaled := false
	actions := make([]action, len(ordered))
	defer func() {
		if err == nil {
			return
		}
		if !journaled {
			err = errors.Join(err, root.RemoveAll(verify.WorkDir))
		} else if undoErr := p.undo(root, actions); undoErr != nil {
			err = fmt.Errorf("%w. Putting the project back failed as well: %w. The earlier files are in %s/old", err, undoErr, verify.WorkDir)
		} else {
			err = fmt.Errorf("%w. The project is as it was before", err)
		}
	}()
	for _, dir := range []string{verify.WorkDir, verify.WorkDir + "/new", verify.WorkDir + "/old"} {
		if err := root.Mkdir(dir, 0o700); err != nil {
			return err
		}
	}
	for i, c := range ordered {
		actions[i] = action{c.path, sumOf(c.before), sumOf(c.next)}
		mode := fs.FileMode(0o644)
		if c.executable {
			mode = 0o755
		}
		if c.before != nil {
			info, err := root.Lstat(c.path)
			if err != nil {
				return err
			}
			mode = info.Mode().Perm()
			if err := writeFile(root, workFile("old", i), c.before, mode); err != nil {
				return err
			}
		}
		if c.next != nil {
			if err := writeFile(root, workFile("new", i), c.next, mode); err != nil {
				return err
			}
		}
	}
	data, err := json.Marshal(actions)
	if err != nil {
		return err
	}
	if err := writeFile(root, journalName+".part", data, 0o600); err != nil {
		return err
	}
	if err := root.Rename(journalName+".part", journalName); err != nil {
		return err
	}
	journaled = true
	afterStep(0)
	for i, c := range ordered {
		current, err := p.current(c.path)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, c.before) || (current == nil) != (c.before == nil) {
			return fmt.Errorf("%s was changed by somebody else while slipstock was working", c.path)
		}
		if c.next == nil {
			if err := root.Remove(c.path); err != nil {
				return err
			}
			prune(root, c.path)
		} else {
			if err := root.MkdirAll(path.Dir(c.path), 0o755); err != nil {
				return err
			}
			if err := root.Rename(workFile("new", i), c.path); err != nil {
				return err
			}
		}
		afterStep(i + 1)
	}
	// Without the journal the change is final. What is left of the work folder has no meaning.
	if err := root.Remove(journalName); err != nil {
		return err
	}
	_ = root.RemoveAll(verify.WorkDir)
	return nil
}

func writeFile(root *os.Root, name string, data []byte, mode fs.FileMode) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	// The files have to be on the disk before the journal that relies on them. The journal comes last, and its
	// complete flush also covers the files before it.
	if _, err = file.Write(data); err == nil {
		if strings.HasPrefix(name, journalName) {
			err = file.Sync()
		} else {
			err = flush(file)
		}
	}
	return errors.Join(err, file.Chmod(mode), file.Close())
}
