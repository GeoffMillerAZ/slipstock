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

	"github.com/geoffmilleraz/slipstock/kit"
	"github.com/geoffmilleraz/slipstock/verify"
)

// AdoptOptions describe copies that exist.
type AdoptOptions struct {
	DryRun   bool
	Dir      string
	Revision string
}

// Edit is a copy that differs from the kit.
type Edit struct {
	File    string `json:"file"`
	Added   int    `json:"linesAdded"`
	Removed int    `json:"linesRemoved"`
}

// Adoption says how existing copies compare with the kit.
type Adoption struct {
	DryRun   bool     `json:"dryRun"`
	Kit      string   `json:"kit"`
	Version  string   `json:"version"`
	Revision string   `json:"revision"`
	Dir      string   `json:"dir"`
	Trim     string   `json:"trim,omitempty"`
	Tests    bool     `json:"tests"`
	Asked    []string `json:"asked"`
	Files    int      `json:"files"`    // files that come from the kit
	Same     int      `json:"same"`     // of those, the ones without an edit
	Edited   []Edit   `json:"edited"`   // files with an edit
	Added    []string `json:"added"`    // files that the kit does not have
	Missing  []string `json:"missing"`  // files that the copied packages have in the kit and not here
	Loose    []string `json:"loose"`    // files that no copied package needs, kept because a script may use them
	Unused   []string `json:"unused"`   // copied packages that nothing in the project needs
	Problems []string `json:"problems"` // files that nobody may take from the kit
	Closed   []string `json:"closed"`   // what the kit does not offer to public projects, although this one has it
	Notes    []string `json:"notes"`
}

// Adopt writes the lock for copies that somebody made without slipstock. It changes no copy.
func (p *Project) Adopt(kitName string, options AdoptOptions) (*Adoption, error) {
	release, err := p.begin(Options{DryRun: options.DryRun})
	if err != nil {
		return nil, err
	}
	defer release()
	pl, err := p.plan(Options{DryRun: options.DryRun})
	if err != nil {
		return nil, err
	}
	t := &target{name: kitName}
	if existing := pl.targets[kitName]; existing != nil {
		t.old, t.had = existing.old, true
	}
	options.Dir = strings.TrimSuffix(filepath.ToSlash(filepath.Clean(options.Dir)), "/")
	if err := p.checkPlace(options.Dir); err != nil {
		return nil, err
	}
	for other, entry := range p.Lock.Kits {
		if other != kitName && verify.Overlap(entry.Dir, options.Dir) {
			return nil, fmt.Errorf("the folder %s belongs to the kit %s", options.Dir, other)
		}
	}
	if t.src, err = p.registry.Load(kitName, options.Revision); err != nil {
		return nil, err
	}
	t.entry = verify.Kit{Dir: options.Dir, Revision: t.src.Revision, Version: t.src.Version, Files: map[string]string{}}
	pl.targets[kitName] = t

	present := []string{} // paths inside the folder
	err = filepath.WalkDir(p.file(options.Dir), func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || entry.Name() == ".DS_Store" {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s is a link. Copies must be ordinary files", p.rel(name))
		}
		rel, err := filepath.Rel(p.file(options.Dir), name)
		present = append(present, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		return nil, err
	}
	var matched map[string]string
	t.entry.Trim, matched = layout(t.src, present)
	if len(matched) == 0 {
		return nil, fmt.Errorf("no file in %s has the path of a file in %s at %s. Check the folder and the revision", options.Dir, kitName, t.src.Version)
	}
	// The lock so far decides which files slipstock counts as the project's own code. All of these are copies.
	inside := map[string]string{}
	for rel := range matched {
		inside[options.Dir+"/"+rel] = kitName
	}
	for i, u := range pl.uses {
		if inside[u.file] != "" {
			pl.uses[i].copied = kitName
		} else if u.copied == kitName {
			pl.uses[i].copied = ""
		}
	}
	a := &Adoption{
		DryRun: options.DryRun, Kit: kitName, Version: t.src.Version, Revision: t.src.Revision, Dir: options.Dir, Trim: t.entry.Trim,
		Edited: []Edit{}, Added: []string{}, Missing: []string{}, Loose: []string{}, Unused: []string{}, Problems: []string{}, Closed: []string{}, Notes: []string{},
	}
	files, closed := []string{}, map[string]bool{}
	for _, rel := range present {
		if file, ok := matched[rel]; ok {
			files = append(files, file)
		} else {
			a.Added = append(a.Added, options.Dir+"/"+rel)
		}
	}
	if err := t.src.Preload(files); err != nil {
		return nil, err
	}
	if t.src.SharesLicense() && p.licensed() {
		// Copies made by hand usually have the kit's license. Then the next slipstock get puts the notice in its place.
		current, err := os.ReadFile(p.file(t.entry.Path(notice(t.src))))
		if errors.Is(err, fs.ErrNotExist) || bytes.Equal(current, noticeText(kitName)) {
			t.entry.License = "project"
		}
	}
	for _, file := range files {
		place := t.entry.Path(file)
		current, err := os.ReadFile(p.file(place))
		if err != nil {
			return nil, err
		}
		content, same, err := pl.closest(t, file, current)
		if err != nil {
			return nil, err
		}
		t.entry.Files[file] = verify.Hash(content)
		if same {
			a.Same++
		} else {
			added, removed := lineChanges(content, current)
			a.Edited = append(a.Edited, Edit{place, added, removed})
		}
		if pattern, refused := t.src.Never(file); refused {
			a.Problems = append(a.Problems, place+" is covered by "+pattern+" in the kit's "+kit.SpecName)
		} else if pl.public && !kit.IsLicense(path.Base(file)) && !t.src.Public(file) {
			closed[path.Dir(file)] = true
		}
	}
	a.Closed = sortedKeys(closed)
	if pl.public {
		a.Notes = append(a.Notes, historyNote)
	}
	a.Files = len(files)
	if err := pl.adoptPackages(t, files, a); err != nil {
		return nil, err
	}
	t.entry.Asked, a.Asked = a.Asked, append([]string{}, a.Asked...)
	if options.DryRun {
		return a, nil
	}
	lock := p.Lock
	lock.Kits = map[string]verify.Kit{}
	for name, entry := range p.Lock.Kits {
		lock.Kits[name] = entry
	}
	lock.Kits[kitName] = t.entry
	data, err := encodeLock(lock)
	if err != nil || bytes.Equal(data, p.raw) {
		return a, err
	}
	var before []byte
	if p.exists {
		before = p.raw
	}
	return a, p.apply([]change{{path: verify.LockName, before: before, next: data}})
}

// layout finds out whether the copies leave out the kit's trim folder, and pairs them with the kit's files.
func layout(src *kit.Kit, present []string) (trim string, matched map[string]string) {
	for _, candidate := range slices.Compact([]string{"", src.Spec.Trim}) {
		pairs := map[string]string{}
		for _, rel := range present {
			for _, file := range []string{candidate + rel, rel} {
				if src.Has(file) && verify.TrimPath(candidate, file) == rel {
					pairs[rel] = file
					break
				}
			}
		}
		if len(pairs) > len(matched) {
			trim, matched = candidate, pairs
		}
	}
	return trim, matched
}

// closest finds the form of a kit's file that is the same as the copy, or the one that is most like it.
func (pl *planner) closest(t *target, file string, current []byte) (content []byte, same bool, err error) {
	best := -1
	headed := bytes.HasPrefix(current, []byte(header(t.name)))
	for _, s := range styles {
		if s.header && !headed {
			continue
		}
		candidate, err := pl.copyOf(t, t.src, file, t.entry.License, s)
		if err != nil {
			return nil, false, err
		}
		if bytes.Equal(candidate, current) {
			return candidate, true, nil
		}
		if added, removed := lineChanges(candidate, current); best < 0 || added+removed < best {
			best, content = added+removed, candidate
		}
	}
	return content, false, nil
}

// lineChanges counts lines that only one side has. It is a measure, not a diff.
func lineChanges(old, new []byte) (added, removed int) {
	count := map[string]int{}
	for line := range bytes.Lines(old) {
		count[string(line)]++
	}
	for line := range bytes.Lines(new) {
		if count[string(line)] > 0 {
			count[string(line)]--
		} else {
			added++
		}
	}
	for _, n := range count {
		removed += n
	}
	return added, removed
}

func (pl *planner) adoptPackages(t *target, files []string, a *Adoption) error {
	have := map[string]bool{}
	copied := map[string]bool{}
	for _, file := range files {
		have[file] = true
		if strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
			copied[path.Dir(file)] = true
		}
	}
	asked, helpers := map[string]bool{}, map[string]bool{}
	reach := func(dirs []string) (*kit.Closure, error) {
		roots := []kit.Root{}
		for _, dir := range dirs {
			roots = append(roots, kit.Root{Node: kit.Node{Kit: t.name, Dir: dir}})
		}
		return kit.Walk(roots, func(to kit.Node, _ string, _ *kit.Step) (*kit.Kit, error) {
			if to.Kit == t.name {
				return t.src, nil
			}
			return nil, nil
		})
	}
	for _, u := range pl.uses {
		if name, rel, ok := pl.place(map[string]verify.Kit{t.name: t.entry}, u.path); ok && name == t.name && u.copied != t.name {
			if dir := t.folder(t.src, rel); t.src.HasPackage(dir) {
				asked[dir] = true
			}
		}
	}
	for dir := range copied {
		if !t.src.HasPackage(dir) {
			continue
		}
		if p, err := t.src.Package(dir); err == nil && p.Name == "main" {
			asked[dir] = true
		}
	}
	if len(asked) == 0 {
		for dir := range copied {
			if t.src.HasPackage(dir) {
				asked[dir] = true
			}
		}
	}
	// Helpers that only the copied tests use count as wanted, together with those tests.
	for _, file := range files {
		if !strings.HasSuffix(file, "_test.go") || !t.src.Has(file) {
			continue
		}
		data, err := t.src.Read(file)
		if err != nil {
			return err
		}
		spans, err := goImports(file, data)
		if err != nil {
			continue // Test data can be broken on purpose.
		}
		for _, s := range spans {
			if edge, ok, err := t.src.Resolve(s.path, path.Dir(file)); err == nil && ok && edge.To.Kit == t.name && copied[edge.To.Dir] && edge.To.Dir != path.Dir(file) {
				helpers[edge.To.Dir] = true
			}
		}
	}
	closure, err := reach(sortedKeys(asked))
	if err != nil {
		return err
	}
	for dir := range helpers {
		if closure.Found[kit.Node{Kit: t.name, Dir: dir}] == nil {
			asked[dir] = true
		}
	}
	if closure, err = reach(sortedKeys(asked)); err != nil {
		return err
	}
	needed := map[string]bool{}
	tests, testsHere := map[string]bool{}, 0
	for _, step := range closure.Steps {
		if step.Package == nil {
			continue
		}
		delete(copied, step.Dir)
		for _, file := range step.Package.Files {
			needed[file] = true
		}
		found, err := t.src.TestsOf(step.Package, func(node kit.Node) bool { return closure.Found[node] != nil })
		if err != nil {
			return err
		}
		for _, file := range found.Files {
			tests[file] = true
			if have[file] {
				testsHere++
			}
		}
	}
	// Most of the tests are here when somebody copied them on purpose. A few are kept one by one, like files.
	a.Tests = testsHere > 0 && 2*testsHere >= len(tests)
	t.entry.Tests = a.Tests
	for _, file := range t.src.Licenses(sortedKeys(needed)) {
		if t.entry.License != "project" || path.Dir(file) != "." {
			needed[file] = true
		}
	}
	for _, file := range sortedKeys(needed) {
		if !have[file] {
			a.Missing = append(a.Missing, t.entry.Path(file))
		}
	}
	for _, dir := range sortedKeys(copied) {
		a.Unused = append(a.Unused, t.entry.Path(dir))
	}
	// slipstock cannot see what a script or a document uses, so a file that no package needs stays wanted. The files
	// of a package that nothing needs do not.
	for _, file := range files {
		if !needed[file] && !(a.Tests && tests[file]) && !copied[path.Dir(file)] && file != notice(t.src) {
			asked[kit.FilePrefix+file] = true
			a.Loose = append(a.Loose, t.entry.Path(file))
		}
	}
	a.Asked = sortedKeys(asked)
	return nil
}
