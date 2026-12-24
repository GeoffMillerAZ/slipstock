// Package project keeps a Go module's copies of kit packages: it plans a change, merges it with local
// edits, and writes all of it or nothing.
package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/geoffmilleraz/slipstock/kit"
	"github.com/geoffmilleraz/slipstock/verify"
)

// Project is a Go module on disk.
type Project struct {
	Root   string
	Module string
	Lock   verify.Lock

	registry *kit.Registry
	goLine   string
	requires map[string]string
	exists   bool // there is a lock
	raw      []byte
}

// Open finds the module that contains dir. When an earlier command was interrupted, it first puts the
// project back as it was before that command.
func Open(dir string, registry *kit.Registry) (*Project, error) {
	root, err := verify.Root(dir)
	if err != nil {
		return nil, err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return nil, err
	}
	p := &Project{Root: root, registry: registry}
	if _, err := os.Lstat(filepath.Join(root, verify.WorkDir)); err == nil {
		release, err := p.reserve()
		if err != nil {
			return nil, err
		}
		release()
	}
	return p, p.read()
}

func (p *Project) read() error {
	data, err := os.ReadFile(filepath.Join(p.Root, "go.mod"))
	if err != nil {
		return err
	}
	mod, err := modfile.ParseLax("go.mod", data, nil)
	if err != nil {
		return err
	}
	if mod.Module == nil {
		return fmt.Errorf("%s has no module line", filepath.Join(p.Root, "go.mod"))
	}
	p.Module, p.requires, p.goLine = mod.Module.Mod.Path, map[string]string{}, ""
	if mod.Go != nil {
		p.goLine = mod.Go.Version
	}
	for _, r := range mod.Require {
		p.requires[r.Mod.Path] = r.Mod.Version
	}
	p.raw, err = os.ReadFile(filepath.Join(p.Root, verify.LockName))
	if errors.Is(err, fs.ErrNotExist) {
		p.Lock, p.exists = verify.Lock{Format: 1, Kits: map[string]verify.Kit{}}, false
		return nil
	}
	if err != nil {
		return err
	}
	p.exists = true
	p.Lock, err = verify.ParseLock(p.raw)
	if p.Lock.Kits == nil {
		p.Lock.Kits = map[string]verify.Kit{}
	}
	return err
}

// Problem is a result that a person has to act on. The command worked, and nothing was changed.
type Problem struct{ Text string }

func (p *Problem) Error() string { return p.Text }

func problem(format string, args ...any) error { return &Problem{fmt.Sprintf(format, args...)} }

func encodeLock(lock verify.Lock) ([]byte, error) {
	for name, entry := range lock.Kits {
		entry.Asked = slices.Compact(slices.Sorted(slices.Values(entry.Asked)))
		if entry.Asked == nil {
			entry.Asked = []string{}
		}
		lock.Kits[name] = entry
	}
	data, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	// What is written must be readable, so a mistake shows up now and not in the next command.
	_, err = verify.ParseLock(data)
	return data, err
}

// checkPlace reports why a folder of the project cannot hold copies.
func (p *Project) checkPlace(dir string) error {
	if err := verify.CheckDir(dir); err != nil {
		return err
	}
	if err := module.CheckImportPath(p.Module + "/" + dir); err != nil {
		return err
	}
	current := ""
	for _, part := range strings.Split(dir, "/") {
		current = path.Join(current, part)
		info, err := os.Lstat(p.file(current))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is a link or a file. Copies need an ordinary folder", current)
		}
		if _, err := os.Lstat(p.file(current + "/go.mod")); err == nil {
			return fmt.Errorf("%s has its own go.mod, so the project could not import what is in it. Remove that file or choose another folder with -dir", current)
		}
	}
	return filepath.WalkDir(p.file(dir), func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == "testdata" {
			return fs.SkipDir
		}
		if entry.Name() == "go.mod" && !entry.IsDir() {
			return fmt.Errorf("%s makes its folder a separate module, so the project could not import what is in it. Remove it first", p.rel(name))
		}
		return nil
	})
}

func (p *Project) file(rel string) string { return filepath.Join(p.Root, filepath.FromSlash(rel)) }

func (p *Project) rel(name string) string {
	rel, err := filepath.Rel(p.Root, name)
	if err != nil {
		return name
	}
	return filepath.ToSlash(rel)
}

// current reads a file of the project. It returns nil when there is none, and refuses links.
func (p *Project) current(rel string) ([]byte, error) {
	at := ""
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		at = path.Join(at, part)
		info, err := os.Lstat(p.file(at))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if i < len(parts)-1 && !info.IsDir() || i == len(parts)-1 && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not an ordinary file or folder, so slipstock leaves it alone. Move it away first", at)
		}
	}
	data, err := os.ReadFile(p.file(rel))
	if data == nil && err == nil {
		data = []byte{}
	}
	return data, err
}

// use is one import of the project.
type use struct {
	file   string // the file that has it
	path   string
	copied string // the kit whose unchanged copy the file is, or nothing
}

// uses lists the imports in all Go files of the module, for all platforms and with tests.
func (p *Project) uses() ([]use, error) {
	pristine := map[string][2]string{}
	for name, entry := range p.Lock.Kits {
		for file, sum := range entry.Files {
			pristine[entry.Path(file)] = [2]string{name, sum}
		}
	}
	found := []use{}
	err := filepath.WalkDir(p.Root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		base := entry.Name()
		if entry.IsDir() {
			if name != p.Root && (base == "testdata" || base == "vendor" || base == "node_modules" || base[0] == '.' || base[0] == '_') {
				return fs.SkipDir
			}
			return nil
		}
		templ := strings.HasSuffix(base, ".templ")
		if !entry.Type().IsRegular() || !strings.HasSuffix(base, ".go") && !templ {
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		rel := p.rel(name)
		f, err := parser.ParseFile(token.NewFileSet(), rel, data, parser.ImportsOnly)
		if err != nil {
			// The Go code that templ writes from the file is read anyway. A nested module can hold broken Go on purpose.
			if templ || p.nested(path.Dir(rel)) {
				return nil
			}
			return fmt.Errorf("%w. slipstock has to read the project's imports, so correct this file first", err)
		}
		u := use{file: rel}
		if known, ok := pristine[rel]; ok && verify.Hash(data) == known[1] {
			u.copied = known[0]
		}
		for _, spec := range f.Imports {
			if u.path, err = strconv.Unquote(spec.Path.Value); err != nil {
				return err
			}
			found = append(found, u)
		}
		return nil
	})
	return found, err
}

func (p *Project) nested(dir string) bool {
	for ; dir != "."; dir = path.Dir(dir) {
		if _, err := os.Lstat(p.file(dir + "/go.mod")); err == nil {
			return true
		}
	}
	return false
}

// place finds the kit whose folder an import path of the project leads to, with the path inside that folder.
func (p *Project) place(kits map[string]verify.Kit, importPath string) (name, rel string, ok bool) {
	local, ok := strings.CutPrefix(importPath, p.Module+"/")
	if !ok {
		return "", "", false
	}
	for name, entry := range kits {
		if local == entry.Dir {
			return name, ".", true
		}
		if rel, ok := strings.CutPrefix(local, entry.Dir+"/"); ok {
			return name, rel, true
		}
	}
	return "", "", false
}

// folders maps the package folders inside a kit's folder to where they are in the kit.
func folders(entry verify.Kit) map[string]string {
	dirs := map[string]string{}
	for file := range entry.Files {
		dir := path.Dir(file)
		dirs[verify.TrimPath(entry.Trim, dir)] = dir
	}
	return dirs
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.AppendSeq([]string{}, slices.Values(slices.Sorted(maps.Keys(m))))
}
