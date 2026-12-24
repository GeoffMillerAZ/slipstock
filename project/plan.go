package project

import (
	"bytes"
	"errors"
	"fmt"
	"go/version"
	"os"
	"path"
	"slices"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/geoffmilleraz/slipstock/kit"
	"github.com/geoffmilleraz/slipstock/verify"
)

// Options change how a command works. The zero value is the ordinary case.
type Options struct {
	DryRun bool // plan and report, but change nothing
	Merge  bool // write conflict marks where an edit and the kit's change touch the same lines
}

// GetOptions are the settings of a kit in this project. Leave one empty to keep what the lock says.
type GetOptions struct {
	Options
	Dir    string   // the folder for the copies. The usual one is internal/ and the kit's name
	Tests  bool     // copy tests as well, from now on
	Public bool     // apply the rules for a public project from now on
	Allow  []string // texts that a public project may show
}

// KitChange says what happens to one kit.
type KitChange struct {
	Kit      string   `json:"kit"`
	Before   string   `json:"before,omitempty"` // the version so far
	Version  string   `json:"version"`
	Revision string   `json:"revision"`
	Dir      string   `json:"dir"`
	Import   string   `json:"import"`         // what the import path of every copy starts with
	Trim     string   `json:"trim,omitempty"` // the leading folder of kit paths that the copies leave out
	Asked    []string `json:"asked"`
	Packages []string `json:"packages"`
	Files    int      `json:"files"`
}

// Result says what a command changed, or would change.
type Result struct {
	DryRun    bool        `json:"dryRun"`
	Kits      []KitChange `json:"kits"`
	Added     []string    `json:"added"`
	Changed   []string    `json:"changed"`
	Removed   []string    `json:"removed"`
	Merged    []string    `json:"merged"`    // edited files that also got the kit's change
	Kept      []string    `json:"kept"`      // edited files that the kit did not change
	Conflicts []string    `json:"conflicts"` // edited files in which both changed the same lines, or with marks
	Marked    int         `json:"marked"`    // of those, the files that this change writes conflict marks into
	Modules   []kit.Need  `json:"modules"`   // outside modules that go.mod is missing or has too old
	Left      []kit.Left  `json:"left"`      // tests that stay in the kit
	Shown     []Shown     `json:"shown"`     // what a public project shows of the changed kits
	Notes     []string    `json:"notes"`
	Lock      bool        `json:"lock"` // whether slipstock.lock changes

	LinesAdded   int `json:"linesAdded"`
	LinesRemoved int `json:"linesRemoved"`
}

type target struct {
	name  string
	entry verify.Kit // what the lock will say
	old   verify.Kit // what it says now
	had   bool
	src   *kit.Kit // the kit at the wanted revision, or nil when nothing about it changes
	base  *kit.Kit // the kit at the revision in the lock
	whole bool     // work out the full set again, instead of adding to it

	unlicensed bool // the copies come without any license

	roots    []kit.Root
	files    map[string]bool   // what to copy, by path in the kit
	dirs     map[string]string // folders in the project and where they are in the kit
	packages map[string]bool
	oldDirs  map[string]string // the same as dirs, for the copies that are there now
}

// change is one file to write or, when next is nil, to remove.
type change struct {
	path       string
	before     []byte // nil when there is no file
	next       []byte
	executable bool
}

type planner struct {
	*Project
	options Options
	public  bool
	allow   []string
	targets map[string]*target
	uses    []use
	closure *kit.Closure
	result  *Result
	changes []change
	stops   []string // files that need a decision by a person
	sides   []string // commands that show the kit's side, where conflict marks would help
	dropped []kit.Node
	reveals []verify.Problem
	closed  []closed
}

// closed is something that a kit does not offer to public projects.
type closed struct {
	kit, add string // add is what the kit's owner would list
	chain    []string
}

// plan starts a change, which begins with the project's imports.
func (p *Project) plan(options Options) (*planner, error) {
	pl := p.compared(options)
	var err error
	pl.uses, err = p.uses()
	return pl, err
}

// compared is enough to compare copies with the kit. It also works while a file cannot be read as Go.
func (p *Project) compared(options Options) *planner {
	pl := &planner{
		Project: p, options: options, public: p.Lock.Public, allow: p.Lock.Allow, targets: map[string]*target{},
		result: &Result{
			DryRun: options.DryRun, Kits: []KitChange{}, Added: []string{}, Changed: []string{}, Removed: []string{}, Merged: []string{},
			Kept: []string{}, Conflicts: []string{}, Modules: []kit.Need{}, Left: []kit.Left{}, Shown: []Shown{}, Notes: []string{},
		},
	}
	p.registry.KeepAsModules(sortedKeys(p.requires))
	for name, entry := range p.Lock.Kits {
		pl.targets[name] = &target{name: name, entry: entry, old: entry, had: true}
	}
	return pl
}

func (pl *planner) note(format string, args ...any) {
	if text := fmt.Sprintf(format, args...); !slices.Contains(pl.result.Notes, text) {
		pl.result.Notes = append(pl.result.Notes, text)
	}
}

// folder finds the kit's folder for a folder of the project.
func (t *target) folder(src *kit.Kit, rel string) string {
	if dir, ok := t.dirs[rel]; ok {
		return dir
	}
	if t.oldDirs == nil {
		t.oldDirs = folders(t.old)
	}
	if dir, ok := t.oldDirs[rel]; ok && (src == nil || src.HasPackage(dir)) {
		return dir
	}
	full := path.Join(t.entry.Trim, rel)
	if t.entry.Trim != "" && src != nil && !src.HasPackage(full) && src.HasPackage(rel) {
		return rel
	}
	return full
}

// start adds a kit to the project, or prepares one that is there, at the given revision.
func (pl *planner) start(name, revision, dir string) (*target, error) {
	t := pl.targets[name]
	if t == nil {
		t = &target{name: name}
	}
	if revision == "" && t.had {
		revision = t.old.Revision
	}
	if pl.public {
		if err := pl.registry.Refresh(name); err != nil {
			return nil, err
		}
	}
	src, err := pl.registry.Load(name, revision)
	if err != nil {
		return nil, err
	}
	if src.Module == pl.Module {
		return nil, fmt.Errorf("this project is the kit %s itself", name)
	}
	t.src = src
	if !t.had && t.entry.Dir == "" {
		if dir == "" {
			dir = "internal/" + name
		}
		t.entry.Dir, t.entry.Trim = dir, src.Spec.Trim
		for other, entry := range pl.targets {
			if other != name && verify.Overlap(entry.entry.Dir, dir) {
				return nil, fmt.Errorf("the folder %s belongs to the kit %s. Choose another with -dir", dir, other)
			}
		}
	} else if dir != "" && dir != t.entry.Dir {
		return nil, fmt.Errorf("the copies of %s are in %s, and the project's code imports them from there. To move them, move the folder, change the imports, and run: slipstock adopt %s -dir %s -at %s", name, t.entry.Dir, name, dir, t.old.Revision)
	}
	if err := pl.checkPlace(t.entry.Dir); err != nil {
		return nil, err
	}
	if entries, _ := os.ReadDir(pl.file(t.entry.Dir)); !t.had && len(entries) > 0 {
		return nil, fmt.Errorf("the folder %s already holds files, and slipstock wants a folder of its own. When they are copies of %s, take them over with: slipstock adopt %s -dir %s -at REVISION. Otherwise choose another folder with -dir.\nWhen slipstock.lock was deleted, bring it back first, for example with: git checkout -- slipstock.lock", t.entry.Dir, name, name, t.entry.Dir)
	}
	t.entry.Revision, t.entry.Version = src.Revision, src.Version
	t.entry.License = ""
	if src.SharesLicense() {
		if pl.licensed() {
			t.entry.License = "project"
		} else {
			pl.note("%s lets its copies carry this project's license, and the project has no license file. So they carry the kit's", name)
		}
	}
	for _, pattern := range src.Unmatched() {
		pl.note("%s of %s has the pattern %q, which matches no file. Check its spelling", kit.SpecName, name, pattern)
	}
	pl.targets[name] = t
	return t, nil
}

// source tells the walk where to read a package. It returns nil for a package that is already in the
// project and does not change.
func (pl *planner) source(to kit.Node, hint string, from *kit.Step) (*kit.Kit, error) {
	t := pl.targets[to.Kit]
	if t != nil && t.src != nil {
		return t.src, nil
	}
	if t != nil {
		if hasFolder(t.old, to.Dir) {
			return nil, nil
		}
	}
	revision := hint
	if t != nil {
		revision = ""
	}
	t, err := pl.start(to.Kit, revision, "")
	if err != nil {
		var unknown *kit.UnknownError
		if errors.As(err, &unknown) && from != nil {
			return nil, fmt.Errorf("%s needs %s: %w", from.Kit, to, err)
		}
		return nil, err
	}
	if !t.had && from != nil {
		if hint == "" {
			pl.note("%s does not say which revision of %s it was built with, so the project gets %s", from.Kit, to.Kit, t.src.Version)
		} else {
			pl.note("%s comes along at %s, the revision that %s was built with", to.Kit, t.src.Version, from.Kit)
		}
	}
	return t.src, nil
}

// hasFolder reports whether a package folder of a kit has been copied.
func hasFolder(entry verify.Kit, dir string) bool {
	for file := range entry.Files {
		if path.Dir(file) == dir && strings.HasSuffix(file, ".go") {
			return true
		}
	}
	return false
}

// walk finds every package that is needed and the files to copy.
func (pl *planner) walk() error {
	roots := []kit.Root{}
	for _, name := range sortedKeys(pl.targets) {
		roots = append(roots, pl.targets[name].roots...)
	}
	closure, err := kit.Walk(roots, pl.source)
	if err != nil {
		var step *kit.StepError
		var unknown *kit.UnknownPackageError
		if errors.As(err, &step) && errors.As(err, &unknown) && step.Step.From != nil && step.Step.From.Kit != unknown.Kit {
			return fmt.Errorf("%w\nThe project has %s at %s. A newer revision may have the package: slipstock get %s@REVISION", err, unknown.Kit, unknown.Version, unknown.Kit)
		}
		return err
	}
	pl.closure = closure
	for _, step := range closure.Steps {
		if step.Package == nil {
			continue
		}
		t := pl.targets[step.Kit]
		if t.files == nil {
			t.files, t.dirs, t.packages = map[string]bool{}, map[string]string{}, map[string]bool{}
		}
		for _, file := range step.Package.Files {
			// The owner opens a whole package, except for a file that lies outside its folder.
			add, chain := file, step.Chain
			if step.Dir != "." && strings.HasPrefix(file, step.Dir+"/") {
				add = step.Dir
			} else {
				chain = func() []string { return append(step.Chain(), step.Kit+" "+file) }
			}
			if err := pl.permit(t, file, add, chain); err != nil {
				return err
			}
			t.files[file] = true
		}
		t.packages[step.Dir] = true
		folder := verify.TrimPath(t.entry.Trim, step.Dir)
		if other, ok := t.dirs[folder]; ok && other != step.Dir {
			return fmt.Errorf("%s has the packages %s and %s, and without the leading %q both would be in %s", step.Kit, other, step.Dir, t.entry.Trim, t.entry.Path(step.Dir))
		}
		t.dirs[folder] = step.Dir
	}
	for _, name := range sortedKeys(pl.targets) {
		if err := pl.extras(pl.targets[name]); err != nil {
			return err
		}
	}
	return pl.refusal()
}

// permit checks the kit's rules for one file. What is only closed to public projects is collected, so that one
// refusal names all of it.
func (pl *planner) permit(t *target, file, add string, chain func() []string) error {
	if pattern, refused := t.src.Never(file); refused {
		return problem("%s cannot be copied: the kit's %s lists %q under \"never\".\nIt is reached through:\n  %s\nTake a package that does not need it, or split the package in the kit.",
			file, kit.SpecName, pattern, strings.Join(chain(), "\n  "))
	}
	if pl.public && !t.src.Public(file) && !slices.ContainsFunc(pl.closed, func(c closed) bool { return c.kit == t.name && c.add == add }) {
		pl.closed = append(pl.closed, closed{t.name, add, chain()})
	}
	return nil
}

func (pl *planner) refusal() error {
	if len(pl.closed) == 0 {
		return nil
	}
	first := pl.closed[0]
	add := []string{}
	for _, c := range pl.closed {
		if c.kit == first.kit {
			add = append(add, fmt.Sprintf("%q", c.add))
		}
	}
	return problem("this project is public, and %s does not offer %s to public projects.\nIt is reached through:\n  %s\nWhen strangers may read them, the owner of %s adds these to \"public\" in its %s, on the main branch, and commits that:\n  %s",
		first.kit, first.add, strings.Join(first.chain, "\n  "), first.kit, kit.SpecName, strings.Join(add, ", "))
}

// extras adds what is not found by following imports: parts, tests and licenses.
func (pl *planner) extras(t *target) error {
	if t.src == nil {
		return nil
	}
	if t.files == nil {
		t.files, t.dirs, t.packages = map[string]bool{}, map[string]string{}, map[string]bool{}
	}
	for _, asked := range t.entry.Asked {
		if file, ok := strings.CutPrefix(asked, kit.FilePrefix); ok {
			if err := pl.permit(t, file, file, func() []string { return []string{"asked for", t.name + " " + file} }); err != nil {
				return err
			}
			t.files[file] = true
			continue
		}
		part, ok := strings.CutPrefix(asked, kit.PartPrefix)
		if !ok {
			continue
		}
		files, err := t.src.Part(part)
		if err != nil {
			return err
		}
		for _, file := range files {
			if pattern, never := t.src.Never(file); !never && t.src.Public(asked) {
				t.files[file] = true
				continue
			} else if never {
				return problem("the part %s cannot be copied: the kit's %s lists %q under \"never\", and that covers %s", part, kit.SpecName, pattern, file)
			}
			if err := pl.permit(t, file, asked, func() []string { return []string{"asked for", t.name + " " + asked} }); err != nil {
				return err
			}
			t.files[file] = true
		}
	}
	if t.entry.Tests {
		for _, dir := range sortedKeys(t.packages) {
			p, err := t.src.Package(dir)
			if err != nil {
				return err
			}
			tests, err := t.src.TestsOf(p, func(node kit.Node) bool {
				other := pl.targets[node.Kit]
				if other == nil {
					return false
				}
				return other.packages[node.Dir] || !other.whole && other.had && hasFolder(other.old, node.Dir)
			})
			if err != nil {
				return err
			}
			for _, file := range tests.Files {
				if pattern, refused := t.src.Never(file); refused {
					tests.Left = append(tests.Left, kit.Left{File: file, Why: "the kit lists " + pattern + " under never"})
					continue
				}
				if err := module.CheckFilePath(file); err != nil {
					tests.Left = append(tests.Left, kit.Left{File: file, Why: "its name does not work on every system"})
					continue
				}
				if pl.public && !t.src.Public(file) {
					tests.Left = append(tests.Left, kit.Left{File: file, Why: "the kit does not offer it to public projects"})
					continue
				}
				t.files[file] = true
			}
			for _, edge := range tests.Edges {
				if !edge.Kit() {
					pl.closure.Need(t.src, edge.Import, dir)
				}
			}
			for _, left := range tests.Left {
				if left.Needs != nil {
					pl.offer(&left)
				}
				left.File = t.name + " " + left.File
				pl.result.Left = append(pl.result.Left, left)
			}
		}
	}
	if len(t.files) == 0 {
		return nil
	}
	licenses := t.src.Licenses(sortedKeys(t.files))
	covered := false
	for _, file := range licenses {
		if _, refused := t.src.Never(file); refused {
			continue
		}
		root := path.Dir(file) == "."
		covered = covered || root || t.src.NearestLicense() && kit.IsLicense(path.Base(file))
		if t.entry.License == "project" && root {
			continue
		}
		t.files[file] = true
	}
	if t.entry.License == "project" {
		t.files[notice(t.src)] = true
	} else {
		t.unlicensed = !covered
	}
	return nil
}

// offer decides whether the project can take the package that a test is missing.
func (pl *planner) offer(left *kit.Left) {
	other := pl.targets[left.Needs.Kit]
	if pl.public {
		if other == nil || other.src == nil {
			return
		}
		if !other.src.Public(left.Needs.Dir) {
			left.Why += ", which the kit does not offer to public projects"
			return
		}
	}
	if other != nil && other.src != nil {
		if _, never := other.src.Never(left.Needs.Dir); never {
			left.Why += ", which the kit lists under never"
			return
		}
	}
	left.Take = left.Needs.Kit + " " + left.Needs.Dir
}

// licensed reports whether the project says under which license it ships.
func (p *Project) licensed() bool {
	entries, _ := os.ReadDir(p.Root)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return kit.IsLicense(e.Name()) })
}

// notice is the kit's path of the file that says which license the copies have.
func notice(src *kit.Kit) string {
	for _, file := range src.Licenses([]string{"go.mod"}) {
		if strings.HasPrefix(strings.ToUpper(file), "LICEN") {
			return file
		}
	}
	return "LICENSE.md"
}

func noticeText(kitName string) []byte {
	return []byte("The files in this folder are copies from " + kitName + ". They are used with the permission of\nits owner and ship under this project's license, which is in the project's main folder.\n")
}

func (pl *planner) entries() map[string]verify.Kit {
	entries := map[string]verify.Kit{}
	for name, t := range pl.targets {
		entries[name] = t.entry
	}
	return entries
}

// forward gives the rule that changes imports in a folder of a kit to the project's paths.
func (pl *planner) forward(src *kit.Kit, from string) rename {
	return func(importPath string) (string, bool) {
		edge, ok, err := src.Resolve(importPath, from)
		if err != nil || !ok || !edge.Kit() || pl.targets[edge.To.Kit] == nil {
			return "", false
		}
		return pl.Module + "/" + pl.targets[edge.To.Kit].entry.Path(edge.To.Dir), true
	}
}

// backward is the opposite of forward.
func (pl *planner) backward(src *kit.Kit, from string) rename {
	entries := pl.entries()
	return func(importPath string) (string, bool) {
		name, rel, ok := pl.place(entries, importPath)
		if !ok {
			return "", false
		}
		t := pl.targets[name]
		var other *kit.Kit
		if name == src.Name {
			other = src
		} else {
			other = t.src
		}
		return src.ImportPath(kit.Node{Kit: name, Dir: t.folder(other, rel)}, from), true
	}
}

// copyOf returns the content that a file of the kit has in the project.
func (pl *planner) copyOf(t *target, src *kit.Kit, file, license string, s style) ([]byte, error) {
	if license == "project" && file == notice(src) {
		return noticeText(t.name), nil
	}
	original, err := src.Read(file)
	if err != nil {
		return nil, err
	}
	// A Go file outside the copied packages is data, for example an embedded template. It stays as it is.
	if s.raw || strings.HasSuffix(file, ".go") && !pl.isSource(src, file) {
		return original, nil
	}
	dir := path.Dir(file)
	return render(t.name, file, original, s, pl.forward(src, dir), pl.backward(src, dir))
}

func (pl *planner) isSource(src *kit.Kit, file string) bool {
	if strings.Contains("/"+file, "/testdata/") {
		return false
	}
	if t := pl.targets[src.Name]; t != nil && t.src == src && t.packages != nil {
		return t.packages[path.Dir(file)]
	}
	p, err := src.Package(path.Dir(file))
	return err == nil && (slices.Contains(p.Files, file) || slices.Contains(p.Tests, file))
}

// baseKit reads the kit at the revision in the lock.
func (pl *planner) baseKit(t *target) (*kit.Kit, error) {
	if t.base == nil {
		base, err := pl.registry.Load(t.name, t.old.Revision)
		if err != nil {
			return nil, err
		}
		t.base = base
	}
	return t.base, nil
}

// pristine finds the style in which a file was copied and the content it had then. It returns no content
// when the kit no longer has the old revision or the file cannot be made again.
func (pl *planner) pristine(t *target, file string, current []byte) ([]byte, style) {
	guess := style{header: current == nil || bytes.HasPrefix(current, []byte(header(t.name))), sorted: true}
	base, err := pl.baseKit(t)
	if err != nil {
		return nil, guess
	}
	for _, s := range styles {
		if content, err := pl.copyOf(t, base, file, t.old.License, s); err == nil && verify.Hash(content) == t.old.Files[file] {
			return content, s
		}
	}
	return nil, guess
}

// compare decides what happens to each file.
func (pl *planner) compare() error {
	for _, name := range sortedKeys(pl.targets) {
		t := pl.targets[name]
		if t.src == nil {
			continue
		}
		if err := pl.compareKit(t); err != nil {
			return err
		}
	}
	return nil
}

func (pl *planner) compareKit(t *target) error {
	if err := t.src.Preload(sortedKeys(t.files)); err != nil {
		return err
	}
	sums := map[string]string{}
	if !t.whole {
		for file, sum := range t.old.Files {
			sums[file] = sum
		}
	}
	leaving := map[string]string{} // files that go away, by their path in lower case
	if t.whole {
		for file, sum := range t.old.Files {
			if !t.files[file] {
				leaving[strings.ToLower(t.old.Path(file))] = sum
			}
		}
	}
	origins, spelled := map[string]string{}, map[string]string{}
	for file := range sums {
		origins[t.entry.Path(file)] = file
		spell(spelled, t.entry.Path(file))
	}
	for _, file := range sortedKeys(t.files) {
		if err := module.CheckFilePath(file); err != nil {
			return fmt.Errorf("%s has a file name that does not work on every system, so the file cannot be copied: %w", t.name, err)
		}
		place := t.entry.Path(file)
		if other, ok := origins[place]; ok && other != file {
			return fmt.Errorf("%s has the files %s and %s, which would both be %s in the project", t.name, other, file, place)
		}
		if other, at := spell(spelled, place); other != "" {
			return fmt.Errorf("%s would bring both %s and %s, which are the same on many disks. Take one of them, or rename one in the kit", t.name, other, at)
		}
		origins[place] = file
		sum, err := pl.compareFile(t, file, place, leaving)
		if err != nil {
			return err
		}
		sums[file] = sum
	}
	if t.whole {
		for _, file := range sortedKeys(t.old.Files) {
			if t.files[file] {
				continue
			}
			place := t.old.Path(file)
			current, err := pl.current(place)
			if err != nil {
				return err
			}
			switch {
			case current == nil:
			case verify.Hash(current) == t.old.Files[file]:
				pl.changes = append(pl.changes, change{path: place, before: current})
				pl.result.Removed = append(pl.result.Removed, place)
				pl.result.LinesRemoved += bytes.Count(current, []byte("\n"))
			default:
				pl.stops = append(pl.stops, place+" was edited here, and it would be removed. Send the edit back with slipstock back "+t.name+", or delete the file yourself")
				pl.result.Conflicts = append(pl.result.Conflicts, place)
			}
		}
	}
	t.entry.Files = sums
	slices.Sort(t.entry.Asked)
	return nil
}

// spell remembers how a path and the folders above it are written. It returns the first one that is known with
// other upper and lower case.
func spell(known map[string]string, place string) (other, at string) {
	for at := place; at != "."; at = path.Dir(at) {
		if other, ok := known[strings.ToLower(at)]; ok && other != at {
			return other, at
		}
		known[strings.ToLower(at)] = at
	}
	return "", ""
}

// compareFile decides about one file and returns the hash for the lock.
func (pl *planner) compareFile(t *target, file, place string, leaving map[string]string) (string, error) {
	next, err := pl.copyOf(t, t.src, file, t.entry.License, styles[0])
	if err != nil {
		return "", err
	}
	if bytes.HasPrefix(next, []byte("version https://git-lfs.github.com/spec/")) {
		return "", fmt.Errorf("%s keeps %s in git LFS, and slipstock reads only what is in the repository itself. Commit the file without LFS to copy it", t.name, file)
	}
	current, err := pl.current(place)
	if err != nil {
		return "", err
	}
	old, was := t.old.Files[file]
	if !was && current != nil && verify.Hash(current) == leaving[strings.ToLower(place)] {
		current = nil // Only upper and lower case changed, on a disk that does not tell them apart.
	}
	write := func(content []byte, list *[]string) {
		*list = append(*list, place)
		pl.changes = append(pl.changes, change{place, current, content, t.src.Executable(file)})
		pl.result.LinesAdded += bytes.Count(content, []byte("\n"))
		pl.result.LinesRemoved += bytes.Count(current, []byte("\n"))
	}
	reveals := func(content []byte) {
		if pl.public {
			pl.reveals = append(pl.reveals, pl.rules().Scan(place, content)...)
		}
	}
	if current == nil {
		if was {
			_, s := pl.pristine(t, file, nil)
			if s != styles[0] && s.keeps(file) {
				if next, err = pl.copyOf(t, t.src, file, t.entry.License, s); err != nil {
					return "", err
				}
			}
		}
		write(next, &pl.result.Added)
		reveals(next)
		return verify.Hash(next), nil
	}
	if bytes.Equal(current, next) {
		reveals(next)
		return verify.Hash(next), nil
	}
	// The same content in another form is no edit, for example when somebody removed the first line.
	for _, s := range styles[1:4] {
		if other, err := pl.copyOf(t, t.src, file, t.entry.License, s); err == nil && bytes.Equal(current, other) {
			reveals(other)
			return verify.Hash(other), nil
		}
	}
	if !was {
		return verify.Hash(next), pl.merge(t, place, current, []byte{}, next, reveals, write)
	}
	base, s := pl.pristine(t, file, current)
	if s != styles[0] && s.keeps(file) {
		if next, err = pl.copyOf(t, t.src, file, t.entry.License, s); err != nil {
			return "", err
		}
	}
	sum := verify.Hash(next)
	switch {
	case bytes.Equal(current, next):
		reveals(next)
		return sum, nil
	case verify.Hash(current) == old:
		write(next, &pl.result.Changed)
		reveals(next)
		return sum, nil
	case base == nil:
		why := "the kit's old revision " + t.old.Version + " cannot be read"
		if t.base != nil {
			why = "the project's module path or folder changed since it was copied. Run slipstock adopt to record that"
		}
		pl.stops = append(pl.stops, place+" was edited here and cannot be merged, because "+why)
		pl.result.Conflicts = append(pl.result.Conflicts, place)
		return sum, nil
	case bytes.Equal(base, next) && verify.Marked(current, t.name) && !verify.Marked(base, t.name):
		// The kit has nothing new, but the file cannot stay as it is.
		pl.result.Conflicts = append(pl.result.Conflicts, place)
		pl.note("%s still has conflict marks. Settle them", place)
		reveals(current)
		return sum, nil
	case bytes.Equal(base, next):
		pl.result.Kept = append(pl.result.Kept, place)
		reveals(current)
		return sum, nil
	}
	return sum, pl.merge(t, place, current, base, next, reveals, write)
}

// rules are those of verify, and also know the repositories of the kits. The lock does not hold those.
func (pl *planner) rules() verify.Rules {
	kits := sortedKeys(pl.targets)
	for _, t := range pl.targets {
		if t.src != nil {
			if parts := strings.Split(t.src.Module, "/"); len(parts) > 2 {
				kits = append(kits, parts[2])
			}
		}
	}
	return verify.Rules{Module: pl.Module, Kits: kits, Allow: pl.allow}
}

func (pl *planner) merge(t *target, place string, current, base, next []byte, reveals func([]byte), write func([]byte, *[]string)) error {
	stop := func(format string, args ...any) {
		pl.stops = append(pl.stops, place+" "+fmt.Sprintf(format, args...))
		pl.result.Conflicts = append(pl.result.Conflicts, place)
	}
	if verify.Marked(current, t.name) && !verify.Marked(base, t.name) {
		stop("still has conflict marks from an earlier merge. Settle them first")
		return nil
	}
	merged, conflicts, err := mergeFiles(current, base, next, t.name+" "+t.src.Version)
	switch {
	case errors.Is(err, errBinary):
		stop("was edited here and changed in the kit, and it is not text, so it cannot be merged. Keep one of the two by hand")
	case err != nil:
		return err
	case conflicts == 0:
		write(merged, &pl.result.Merged)
		reveals(merged)
	case pl.options.Merge:
		write(merged, &pl.result.Conflicts)
		pl.result.Marked++
		reveals(merged)
	case len(base) == 0:
		stop("was added here by hand, and the kit has a different file with that name")
		pl.side(t)
	default:
		stop("was edited here, and the kit changed the same lines")
		pl.side(t)
	}
	return nil
}

func (pl *planner) side(t *target) {
	command := "slipstock diff " + t.name + " -update " + t.entry.Revision[:min(12, len(t.entry.Revision))]
	if !slices.Contains(pl.sides, command) {
		pl.sides = append(pl.sides, command)
	}
}

// finish writes the plan, unless something needs a decision first.
func (pl *planner) finish() (*Result, error) {
	if err := pl.compare(); err != nil {
		return nil, err
	}
	lock := verify.Lock{Format: 1, Public: pl.public, Allow: pl.allow, Kits: map[string]verify.Kit{}}
	for _, name := range sortedKeys(pl.targets) {
		t := pl.targets[name]
		if len(t.entry.Files) > 0 {
			lock.Kits[name] = t.entry
		}
		if t.src == nil || len(t.entry.Files) == 0 && !t.had {
			continue
		}
		c := KitChange{
			Kit: name, Version: t.entry.Version, Revision: t.entry.Revision, Dir: t.entry.Dir, Import: pl.Module + "/" + t.entry.Dir, Trim: t.entry.Trim,
			Asked: append([]string{}, t.entry.Asked...), Packages: sortedKeys(t.packages), Files: len(t.entry.Files),
		}
		if t.had && t.old.Version != t.entry.Version {
			c.Before = t.old.Version
		}
		pl.result.Kits = append(pl.result.Kits, c)
		if pl.public && c.Files > 0 {
			shown, err := show(name, t.src, t.entry)
			if err != nil {
				return nil, err
			}
			before := map[string]bool{}
			if pl.Lock.Public {
				for _, dir := range packages(t.old) {
					before[dir] = true
				}
			}
			for _, dir := range shown.Packages {
				if !before[dir] {
					shown.New = append(shown.New, dir)
				}
			}
			pl.result.Shown = append(pl.result.Shown, shown)
		}
	}
	if pl.public && len(pl.result.Removed) > 0 {
		pl.note(historyNote)
	}
	pl.modules()
	if len(pl.reveals) > 0 {
		lines := []string{}
		for _, r := range pl.reveals {
			lines = append(lines, "  "+r.String())
		}
		return pl.result, problem("this project is public, and the copies would show something private:\n%s\nCorrect it in the kit, or here when it is your own edit. If a text may be shown, allow exactly that text with: -allow TEXT", strings.Join(lines, "\n"))
	}
	if len(pl.stops) > 0 && !pl.options.DryRun {
		text := "nothing was changed, because these files need a decision:\n  " + strings.Join(pl.stops, "\n  ")
		if len(pl.sides) > 0 {
			text += "\nTo get conflict marks to work through, add -merge. To see the kit's side, run: " + strings.Join(pl.sides, " and ")
		}
		return pl.result, &Problem{text}
	}
	for _, stop := range pl.stops {
		pl.note("%s", stop)
	}
	data, err := encodeLock(lock)
	if err != nil {
		return nil, err
	}
	// A missing license matters when its files arrive or change, not on every later command.
	for _, name := range sortedKeys(pl.targets) {
		if t := pl.targets[name]; t.unlicensed && slices.ContainsFunc(pl.changes, func(c change) bool { return strings.HasPrefix(c.path, t.entry.Dir+"/") }) {
			pl.note("%s has no license file, so nobody else may use the copies. Its owner can add one, or write \"license\": \"project\" in its %s", name, kit.SpecName)
		}
	}
	if !bytes.Equal(data, pl.raw) {
		pl.result.Lock = true
		var before []byte
		if pl.exists {
			before = pl.raw
		}
		pl.changes = append(pl.changes, change{path: verify.LockName, before: before, next: data})
	}
	if pl.options.DryRun {
		return pl.result, nil
	}
	return pl.result, pl.apply(pl.changes)
}

// modules lists what go.mod has to provide for the copies.
func (pl *planner) modules() {
	newest := kit.Need{Module: "go"}
	for _, step := range pl.closure.Steps {
		if step.Package == nil {
			continue
		}
		if m := pl.targets[step.Kit].src.ModuleOf(step.Dir); m.Go != "" && (newest.Version == "" || version.Compare("go"+m.Go, "go"+newest.Version) > 0) {
			newest.Version, newest.For = m.Go, step.Node.String()
		}
	}
	for _, name := range sortedKeys(pl.closure.Needs) {
		need := pl.closure.Needs[name]
		if have, ok := pl.requires[name]; name != pl.Module && (!ok || semver.Compare(have, need.Version) < 0) {
			pl.result.Modules = append(pl.result.Modules, need)
		}
		kitName, dir, _ := strings.Cut(need.For, " ")
		if other := pl.targets[kitName].src.Replaced(name, dir); other != "" {
			pl.note("%s is built with %s in place of %s. The project gets the published module, as Go does for everyone who uses a module. Copies that use something only the kit's version has will not build", kitName, other, name)
		}
	}
	goLine := pl.goLine
	if goLine == "" {
		goLine = "1.16"
	}
	if newest.Version != "" && version.Compare("go"+newest.Version, "go"+goLine) > 0 {
		pl.result.Modules = append(pl.result.Modules, newest)
	}
}
