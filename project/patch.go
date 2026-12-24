package project

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/geoffmilleraz/slipstock/internal/git"
	"github.com/geoffmilleraz/slipstock/verify"
)

// Patch is a set of edits in the form that git apply reads.
type Patch struct {
	Kit      string   `json:"kit,omitempty"`
	Revision string   `json:"revision,omitempty"`
	Edited   []string `json:"edited"`
	Added    []string `json:"added"`
	Missing  []string `json:"missing"`
	Notes    []string `json:"notes"`
	Text     string   `json:"patch"`
	Applied  string   `json:"applied,omitempty"` // the checkout that got the patch
}

// Empty reports whether there is nothing to show.
func (p *Patch) Empty() bool { return p.Text == "" }

type pair struct {
	path       string
	old, new   []byte
	executable bool
}

// unified writes both sides to a temporary folder and lets git compare them.
func unified(pairs []pair) (string, error) {
	dir, err := os.MkdirTemp("", "slipstock-diff-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	for _, side := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, side), 0o700); err != nil {
			return "", err
		}
	}
	write := func(side string, p pair, data []byte) error {
		if data == nil {
			return nil
		}
		name := filepath.Join(dir, side, filepath.FromSlash(p.path))
		mode := fs.FileMode(0o644)
		if p.executable {
			mode = 0o755
		}
		return errors.Join(os.MkdirAll(filepath.Dir(name), 0o700), os.WriteFile(name, data, mode))
	}
	for _, p := range pairs {
		if err := errors.Join(write("a", p, p.old), write("b", p, p.new)); err != nil {
			return "", err
		}
	}
	out, err := git.Plain(dir, nil, "-c", "core.quotePath=false", "-c", "core.autocrlf=false", "diff", "--no-index", "--no-prefix",
		"--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", "--binary", "a", "b")
	var failure *git.Failure
	if errors.As(err, &failure) && failure.Code == 1 {
		err = nil
	}
	return string(out), err
}

// edits collects what was changed by hand in one kit's folder. With back, both sides have the form that
// they have in the kit.
func (pl *planner) edits(name string, back bool) (*Patch, []pair, error) {
	t := pl.targets[name]
	if t == nil {
		return nil, nil, pl.notCopied(name)
	}
	patch := &Patch{Kit: name, Revision: t.old.Revision, Edited: []string{}, Added: []string{}, Missing: []string{}, Notes: []string{}}
	note := func(format string, args ...any) { patch.Notes = append(patch.Notes, fmt.Sprintf(format, args...)) }
	pairs := []pair{}
	marked := []string{} // files that must not reach the kit as they are
	for _, file := range sortedKeys(t.old.Files) {
		place := t.old.Path(file)
		current, err := pl.current(place)
		if err != nil {
			return nil, nil, err
		}
		if current != nil && verify.Hash(current) == t.old.Files[file] {
			continue
		}
		base, err := pl.baseKit(t)
		if err != nil {
			return nil, nil, fmt.Errorf("%s was changed here, and comparing it needs the kit: %w", place, err)
		}
		before, s := pl.pristine(t, file, current)
		if before == nil {
			if before, err = pl.copyOf(t, base, file, t.old.License, s); err != nil {
				return nil, nil, err
			}
		}
		if current == nil {
			patch.Missing = append(patch.Missing, place)
			if !back {
				pairs = append(pairs, pair{path: place, old: before, executable: base.Executable(file)})
			}
			continue
		}
		if !back {
			patch.Edited = append(patch.Edited, place)
			pairs = append(pairs, pair{place, before, current, base.Executable(file)})
			continue
		}
		if t.old.License == "project" && file == notice(base) {
			note("%s is slipstock's own notice, so its edit is not part of the patch", place)
			continue
		}
		original, err := base.Read(file)
		if err != nil {
			return nil, nil, err
		}
		if verify.Marked(current, name) && !verify.Marked(original, name) {
			marked = append(marked, place)
			continue
		}
		if !s.raw && !(strings.HasSuffix(file, ".go") && !pl.isSource(base, file)) {
			if current, err = revert(name, file, original, current, pl.backward(base, path.Dir(file))); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", place, err)
			}
			pl.foreign(place, current, note)
		}
		if bytes.Equal(original, current) {
			continue // The edit is the same as the kit's file, for example when only the first line was removed.
		}
		patch.Edited = append(patch.Edited, place)
		pairs = append(pairs, pair{file, original, current, base.Executable(file)})
	}
	known := map[string]bool{}
	for file := range t.old.Files {
		known[t.old.Path(file)] = true
	}
	err := filepath.WalkDir(pl.file(t.old.Dir), func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		place := pl.rel(name)
		if entry.IsDir() || known[place] || entry.Name() == ".DS_Store" {
			return nil
		}
		if entry.Name()[0] == '.' || !entry.Type().IsRegular() {
			note("%s was added by hand and is not part of the patch, because its name starts with a dot or it is a link", place)
			return nil
		}
		current, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if current == nil {
			current = []byte{}
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		patch.Added = append(patch.Added, place)
		item := pair{path: place, new: current, executable: info.Mode()&0o100 != 0}
		if back {
			base, err := pl.baseKit(t)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(filepath.FromSlash(t.old.Dir), filepath.FromSlash(place))
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			item.path = path.Join(t.folder(base, path.Dir(rel)), path.Base(rel))
			if base.Has(item.path) {
				if item.old, err = base.Read(item.path); err != nil {
					return err
				}
				item.executable = base.Executable(item.path)
			}
			if verify.Marked(current, name) && !verify.Marked(item.old, name) {
				marked = append(marked, place)
				return nil
			}
			if !strings.Contains("/"+item.path, "/testdata/") {
				if item.new, err = revert(t.name, item.path, item.old, current, pl.backward(base, path.Dir(item.path))); err != nil {
					return fmt.Errorf("%s: %w", place, err)
				}
				pl.foreign(place, item.new, note)
			}
			if item.old != nil && bytes.Equal(item.old, item.new) {
				patch.Added = patch.Added[:len(patch.Added)-1]
				return nil
			}
		}
		pairs = append(pairs, item)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if len(marked) > 0 {
		return nil, nil, problem("nothing was changed, because these files still have conflict marks:\n  %s\nSettle them and run the command again", strings.Join(marked, "\n  "))
	}
	if back && len(patch.Missing) > 0 {
		note("the patch does not delete anything in the kit. Missing here: %s", strings.Join(patch.Missing, ", "))
	}
	return patch, pairs, nil
}

// foreign warns about imports that the kit cannot have.
func (pl *planner) foreign(place string, content []byte, note func(string, ...any)) {
	imports := []string{}
	if strings.HasSuffix(place, ".go") {
		spans, err := goImports(place, content)
		if err != nil {
			note("%s cannot be read as Go, so its imports are as they are here", place)
			return
		}
		for _, s := range spans {
			if s.path == pl.Module || strings.HasPrefix(s.path, pl.Module+"/") {
				note("%s imports %s, which belongs to this project. The kit cannot import it", place, s.path)
				imports = append(imports, s.path)
			}
		}
	}
	if len(imports) == 0 && bytes.Contains(content, []byte(pl.Module+"/")) {
		note("%s names this project's import path in a comment or a text. That line goes to the kit as it is", place)
	}
}

func (pl *planner) notCopied(name string) error {
	if kits := sortedKeys(pl.Lock.Kits); len(kits) > 0 {
		return fmt.Errorf("this project has no copies from %q. It has copies from: %s", name, strings.Join(kits, ", "))
	}
	return verify.ErrNoLock
}

// Diff returns the edits that were made to copies in this project. Without a name it covers every kit.
func (p *Project) Diff(kitName string) (*Patch, error) {
	pl := p.compared(Options{})
	names := sortedKeys(p.Lock.Kits)
	if len(names) == 0 {
		return nil, verify.ErrNoLock
	}
	if kitName != "" {
		names = []string{kitName}
	}
	all := &Patch{Edited: []string{}, Added: []string{}, Missing: []string{}, Notes: []string{}}
	pairs := []pair{}
	for _, name := range names {
		patch, more, err := pl.edits(name, false)
		if err != nil {
			return nil, err
		}
		all.Edited, all.Added = append(all.Edited, patch.Edited...), append(all.Added, patch.Added...)
		all.Missing, all.Notes = append(all.Missing, patch.Missing...), append(all.Notes, patch.Notes...)
		pairs = append(pairs, more...)
	}
	if len(names) == 1 {
		all.Kit, all.Revision = names[0], p.Lock.Kits[names[0]].Revision
	}
	var err error
	all.Text, err = unified(pairs)
	return all, err
}

// DiffUpdate returns what an update of a kit to a revision would change in this project.
func (p *Project) DiffUpdate(kitName, revision string) (*Patch, *Result, error) {
	pl, err := p.plan(Options{DryRun: true, Merge: true})
	if err != nil {
		return nil, nil, err
	}
	if pl.targets[kitName] == nil {
		return nil, nil, pl.notCopied(kitName)
	}
	if err := pl.want(kitName, revision, nil, GetOptions{}); err != nil {
		return nil, nil, err
	}
	if err := pl.walk(); err != nil {
		return nil, nil, err
	}
	result, err := pl.finish()
	if err != nil {
		return nil, nil, err
	}
	pairs := []pair{}
	for _, c := range pl.changes {
		if c.path != verify.LockName {
			pairs = append(pairs, pair{c.path, c.before, c.next, c.executable})
		}
	}
	text, err := unified(pairs)
	patch := &Patch{Kit: kitName, Revision: pl.targets[kitName].entry.Revision, Edited: []string{}, Added: result.Added, Missing: result.Removed, Notes: result.Notes, Text: text}
	return patch, result, err
}

// Back returns the edits as a patch for the kit, with the kit's paths and imports.
func (p *Project) Back(kitName string) (*Patch, error) {
	pl := p.compared(Options{})
	patch, pairs, err := pl.edits(kitName, true)
	if err != nil {
		return nil, err
	}
	patch.Text, err = unified(pairs)
	return patch, err
}

// BackApply puts the patch into the kit's checkout. It never commits, and it refuses when one of the files
// has uncommitted changes there.
func (p *Project) BackApply(kitName string) (*Patch, error) {
	patch, err := p.Back(kitName)
	if err != nil || patch.Empty() {
		return patch, err
	}
	checkout, ok := p.registry.Checkout(kitName)
	if !ok {
		return nil, fmt.Errorf("kit %s is known by its address only, so there is no checkout to change. Save the patch with: slipstock back %s > fix.patch", kitName, kitName)
	}
	touched, err := git.Plain(checkout, []byte(patch.Text), "apply", "--numstat", "-z", "-")
	if err != nil {
		return nil, err
	}
	dirty := p.registry.Uncommitted(kitName)
	for _, entry := range strings.Split(string(touched), "\x00") {
		if fields := strings.SplitN(entry, "\t", 3); len(fields) == 3 && slices.Contains(dirty, fields[2]) {
			return nil, problem("%s has uncommitted changes in %s, and the patch changes that file too. Commit or undo them first", checkout, fields[2])
		}
	}
	if _, err := git.Plain(checkout, []byte(patch.Text), "apply", "--whitespace=nowarn", "-"); err != nil {
		var failure *git.Failure
		if errors.As(err, &failure) {
			return nil, problem("the patch does not fit what is checked out in %s, because the kit changed since %s:\n  %s\nBring the kit's changes here first with: slipstock get %s", checkout, p.Lock.Kits[kitName].Version, strings.ReplaceAll(strings.TrimSpace(failure.Stderr), "\n", "\n  "), kitName)
		}
		return nil, err
	}
	patch.Applied = checkout
	return patch, nil
}
