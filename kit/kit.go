// Package kit reads the packages of a private Go repository at a commit, without a checkout and without
// running anything from it.
package kit

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/doc"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/geoffmilleraz/slipstock/internal/git"
	"github.com/geoffmilleraz/slipstock/verify"
)

// Kit is one repository at one commit.
type Kit struct {
	Name     string
	Revision string // the full commit hash
	Version  string // a tag, or a date and a short hash
	Module   string // the root module path
	Spec     Spec

	registry *Registry
	git      string
	files    map[string]file
	folders  map[string][]string // the files directly in each folder
	sorted   []string
	modules  []*Module // the deepest folder first
	blobs    map[string][]byte
	packages map[string]*Package
	dirs     []string
	never    []string // from this commit and from the kit's newest commits
	owner    Spec     // the newest slipstock.json, which decides what a project may do with the copies
}

type file struct {
	mode string
	oid  string
}

// Module is one go.mod in the kit.
type Module struct {
	Path string
	Dir  string
	Go   string

	file *modfile.File
	own  bool                  // part of this kit, and not a copy of somebody else's module
	lock map[string]verify.Kit // copies that slipstock made for this module
	// Where each copied folder comes from, by its folder in this kit.
	copies map[string]Node
}

// Node is one package folder of one kit. An empty kit name is not valid.
type Node struct{ Kit, Dir string }

func (n Node) String() string { return n.Kit + " " + n.Dir }

func (r *Registry) read(name, dir, commit string) (*Kit, error) {
	k := &Kit{
		Name: name, Revision: commit, registry: r, git: dir,
		files: map[string]file{}, folders: map[string][]string{}, blobs: map[string][]byte{}, packages: map[string]*Package{},
	}
	out, err := git.Run(dir, nil, "ls-tree", "-r", "-z", "--full-tree", commit)
	if err != nil {
		return nil, err
	}
	for _, entry := range strings.Split(string(out), "\x00") {
		meta, name, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || fields[1] != "blob" {
			continue
		}
		k.files[name] = file{mode: fields[0], oid: fields[2]}
		k.folders[path.Dir(name)] = append(k.folders[path.Dir(name)], name)
	}
	k.sorted = slices.Sorted(maps.Keys(k.files))
	if k.Version, err = readable(dir, commit); err != nil {
		return nil, err
	}
	if k.Has(SpecName) {
		data, err := k.Read(SpecName)
		if err != nil {
			return nil, err
		}
		if k.Spec, err = parseSpec(data); err != nil {
			return nil, err
		}
	}
	if k.Spec.Name != "" && k.Spec.Name != name {
		return nil, fmt.Errorf("the kit calls itself %q. Record it under that name with: slipstock kit %s PATH-OR-URL", k.Spec.Name, k.Spec.Name)
	}
	if err := k.readModules(); err != nil {
		return nil, err
	}
	return k, k.readRules()
}

// readRules reads what the kit's owner allows. A project can ask for an old commit, and the owner may have
// changed their mind since, so the main branch decides. What nobody may take adds up over the newest commits.
func (k *Kit) readRules() error {
	k.never = slices.Clone(k.Spec.Never)
	specs := map[string]Spec{}
	for _, ref := range []string{"HEAD", "refs/heads/main", "refs/heads/master", "refs/remotes/origin/HEAD"} {
		if _, err := git.Run(k.git, nil, "rev-parse", "--verify", "--quiet", ref); err != nil {
			continue
		}
		specs[ref] = Spec{}
		data, err := git.Run(k.git, nil, "cat-file", "blob", ref+":"+SpecName)
		if err != nil {
			continue
		}
		spec, err := parseSpec(data)
		if err != nil {
			return fmt.Errorf("the kit's newest %s at %s: %w", SpecName, ref, err)
		}
		specs[ref] = spec
		k.never = append(k.never, spec.Never...)
	}
	order := []string{"refs/heads/main", "refs/heads/master", "refs/remotes/origin/HEAD", "HEAD"}
	if bare, err := git.Run(k.git, nil, "rev-parse", "--is-bare-repository"); err == nil && strings.TrimSpace(string(bare)) == "true" {
		order = []string{"HEAD"} // A copy of a remote repository. Its HEAD is the main branch.
	}
	for _, ref := range order {
		if spec, ok := specs[ref]; ok {
			k.owner = spec
			break
		}
	}
	return nil
}

// Never returns the rule that keeps a path from being copied by anyone, or nothing.
func (k *Kit) Never(name string) (pattern string, refused bool) {
	for _, pattern := range k.never {
		if matchFold(pattern, name) {
			return pattern, true
		}
	}
	return "", false
}

// Public reports whether the kit's owner lets public projects have a file or a part. A part is written with
// PartPrefix.
func (k *Kit) Public(name string) bool {
	_, never := k.Never(name)
	return !never && slices.ContainsFunc(k.owner.Public, func(pattern string) bool { return match(pattern, name) })
}

// OffersNothing reports whether the kit's owner has not made anything public.
func (k *Kit) OffersNothing() bool { return len(k.owner.Public) == 0 }

// NearestLicense reports whether a folder with a license file of its own is covered by that one alone.
func (k *Kit) NearestLicense() bool { return k.owner.License == "nearest" }

// SharesLicense reports whether the kit's owner lets copies carry the license of the project that takes them.
func (k *Kit) SharesLicense() bool { return k.owner.License == "project" }

// Unmatched lists the kit's rules that cover nothing, which is how a spelling mistake looks.
func (k *Kit) Unmatched() []string {
	unmatched := []string{}
	for _, pattern := range slices.Concat(k.Spec.Public, k.Spec.Never) {
		part, isPart := strings.CutPrefix(pattern, PartPrefix)
		found := isPart && k.Spec.Parts[part] != nil ||
			slices.ContainsFunc(k.sorted, func(name string) bool { return matchFold(pattern, name) })
		if !found {
			unmatched = append(unmatched, pattern)
		}
	}
	return unmatched
}

// Size counts the kit's packages and their lines of Go, without tests.
func (k *Kit) Size() (packages, lines int, err error) {
	names := []string{}
	for _, dir := range k.Dirs() {
		names = append(names, k.goFiles(dir)...)
	}
	if err := k.Preload(names); err != nil {
		return 0, 0, err
	}
	for _, dir := range k.Dirs() {
		n, err := k.Lines(dir)
		if err != nil {
			return 0, 0, err
		}
		packages, lines = packages+1, lines+n
	}
	return packages, lines, nil
}

// Lines counts the lines of Go in a package, without tests.
func (k *Kit) Lines(dir string) (int, error) {
	lines := 0
	for _, name := range k.goFiles(dir) {
		if strings.HasSuffix(name, "_test.go") || k.files[name].mode == "120000" {
			continue
		}
		data, err := k.Read(name)
		if err != nil {
			return 0, err
		}
		lines += bytes.Count(data, []byte("\n"))
	}
	return lines, nil
}

func readable(dir, commit string) (string, error) {
	if tag, err := git.Run(dir, nil, "describe", "--tags", "--exact-match", commit); err == nil {
		return strings.TrimSpace(string(tag)), nil
	}
	out, err := git.Run(dir, nil, "-c", "log.showSignature=false", "show", "-s", "--format=%cs", commit)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)) + "-" + commit[:12], nil
}

func (k *Kit) readModules() error {
	mods, wanted := []string{}, []string{}
	for _, name := range k.sorted {
		if path.Base(name) == "go.mod" && !skipped(path.Dir(name)) {
			mods = append(mods, name)
			if lock := path.Join(path.Dir(name), verify.LockName); k.Has(lock) {
				wanted = append(wanted, lock)
			}
		}
	}
	if len(mods) == 0 {
		return errors.New("the repository has no go.mod")
	}
	if err := k.Preload(slices.Concat(mods, wanted)); err != nil {
		return err
	}
	for _, name := range mods {
		data, err := k.Read(name)
		if err != nil {
			return err
		}
		parsed, err := modfile.ParseLax(name, data, nil)
		if err != nil {
			return err
		}
		if parsed.Module == nil {
			// People put an empty go.mod in a folder to keep Go out of it.
			k.modules = append(k.modules, &Module{Dir: path.Dir(name), file: parsed})
			continue
		}
		// ParseLax leaves out replacements, which are only used for a remark. A file that is too new for this parser still works.
		if strict, err := modfile.Parse(name, data, nil); err == nil {
			parsed = strict
		}
		m := &Module{Path: parsed.Module.Mod.Path, Dir: path.Dir(name), file: parsed, copies: map[string]Node{}}
		if parsed.Go != nil {
			m.Go = parsed.Go.Version
		}
		if lockName := path.Join(m.Dir, verify.LockName); k.Has(lockName) {
			data, err := k.Read(lockName)
			if err != nil {
				return err
			}
			lock, err := verify.ParseLock(data)
			if err != nil {
				return fmt.Errorf("%s: %w", lockName, err)
			}
			m.lock = lock.Kits
			for other, entry := range lock.Kits {
				for file := range entry.Files {
					m.copies[path.Dir(path.Join(m.Dir, entry.Path(file)))] = Node{other, path.Dir(file)}
				}
			}
		}
		k.modules = append(k.modules, m)
	}
	// The module nearest the root names the kit. Others belong to it when their path is below that one.
	slices.SortStableFunc(k.modules, func(a, b *Module) int { return depth(a.Dir) - depth(b.Dir) })
	if k.Module = k.modules[0].Path; k.Module == "" {
		return fmt.Errorf("%s has no module line", path.Join(k.modules[0].Dir, "go.mod"))
	}
	prefix, _, ok := module.SplitPathVersion(k.Module)
	if !ok {
		prefix = k.Module
	}
	if k.modules[0].Dir != "." {
		if parts := strings.Split(prefix, "/"); len(parts) > 3 {
			prefix = strings.Join(parts[:3], "/")
		}
	}
	for _, m := range k.modules {
		m.own = within(m.Path, prefix)
	}
	slices.Reverse(k.modules)
	return nil
}

// below returns name without the leading folder base.
func below(name, base string) string {
	if name == base {
		return ""
	}
	if base == "." {
		return name
	}
	return strings.TrimPrefix(name, base+"/")
}

func depth(dir string) int {
	if dir == "." {
		return 0
	}
	return strings.Count(dir, "/") + 1
}

// skipped reports whether Go leaves a folder out of a module's packages.
func skipped(dir string) bool {
	if dir == "." {
		return false
	}
	for _, part := range strings.Split(dir, "/") {
		if part == "testdata" || part == "vendor" || part == "node_modules" || part[0] == '.' || part[0] == '_' {
			return true
		}
	}
	return false
}

// Has reports whether the commit holds a file.
func (k *Kit) Has(name string) bool {
	_, ok := k.files[name]
	return ok
}

// Executable reports whether a file is marked as a program.
func (k *Kit) Executable(name string) bool { return k.files[name].mode == "100755" }

// Files lists every file of the commit in order.
func (k *Kit) Files() []string { return k.sorted }

// Preload reads several files in one step.
func (k *Kit) Preload(names []string) error {
	oids := []string{}
	asked := map[string]bool{}
	for _, name := range names {
		f, ok := k.files[name]
		if ok && k.blobs[f.oid] == nil && !asked[f.oid] {
			asked[f.oid] = true
			oids = append(oids, f.oid)
		}
	}
	blobs, err := git.Blobs(k.git, oids)
	maps.Copy(k.blobs, blobs)
	return err
}

// Read returns the exact content of an ordinary file.
func (k *Kit) Read(name string) ([]byte, error) {
	f, ok := k.files[name]
	if !ok {
		return nil, fmt.Errorf("the kit has no file %s", name)
	}
	if f.mode == "120000" {
		return nil, fmt.Errorf("%s is a symbolic link in the kit, and links are not copied", name)
	}
	if err := k.Preload([]string{name}); err != nil {
		return nil, err
	}
	return k.blobs[f.oid], nil
}

// ModuleOf returns the module that a folder belongs to.
func (k *Kit) ModuleOf(dir string) *Module {
	for _, m := range k.modules {
		if m.Dir == "." || within(dir, m.Dir) {
			return m
		}
	}
	return nil
}

// under lists the files in a folder and all folders under it.
func (k *Kit) under(dir string) []string {
	if dir == "." {
		return k.sorted
	}
	start, _ := slices.BinarySearch(k.sorted, dir+"/")
	end := start
	for end < len(k.sorted) && strings.HasPrefix(k.sorted[end], dir+"/") {
		end++
	}
	return k.sorted[start:end]
}

// Package is one Go package, for all platforms at once.
type Package struct {
	Dir     string
	Name    string
	Purpose string
	Import  string   // the import path inside the kit
	Files   []string // what a build needs: Go, C and assembly source and embedded files
	Tests   []string // files that end in _test.go
	Edges   []Edge   // what the files without tests import, except the standard library
	Lines   int      // lines of Go

	module *Module
}

// Edge is one import.
type Edge struct {
	Import string
	File   string
	To     Node   // the package it leads to, when that belongs to a kit
	Hint   string // the revision of the other kit that this kit was built with, when it says so
	Module string // the module that provides it, when no kit does
}

// Kit reports whether the import leads to a package of a kit.
func (e Edge) Kit() bool { return e.To.Kit != "" }

var nativeKinds = []string{
	".c", ".cc", ".cpp", ".cxx", ".m", ".h", ".hh", ".hpp", ".hxx", ".f", ".F", ".for", ".f90",
	".s", ".S", ".sx", ".swig", ".swigcxx", ".syso",
}

// UnknownPackageError means that the kit has no such package at this commit.
type UnknownPackageError struct {
	Kit, Version, Dir, Nearest string
}

func (e *UnknownPackageError) Error() string {
	text := fmt.Sprintf("%s has no package %s at %s.", e.Kit, e.Dir, e.Version)
	if e.Nearest != "" {
		text += fmt.Sprintf(" Did you mean %q?", e.Nearest)
	}
	return text + " See what there is with: slipstock list " + e.Kit
}

func (k *Kit) goFiles(dir string) []string {
	files := []string{}
	for _, name := range k.folders[dir] {
		base := path.Base(name)
		if strings.HasSuffix(base, ".go") && base[0] != '.' && base[0] != '_' {
			files = append(files, name)
		}
	}
	return files
}

// Dirs lists every folder that holds a Go package of this kit, whether or not it can be read.
func (k *Kit) Dirs() []string {
	if k.dirs != nil {
		return k.dirs
	}
	dirs := []string{}
	for _, dir := range slices.Sorted(maps.Keys(k.folders)) {
		if skipped(dir) || !slices.ContainsFunc(k.goFiles(dir), func(name string) bool { return !strings.HasSuffix(name, "_test.go") }) {
			continue
		}
		m := k.ModuleOf(dir)
		if m == nil || !m.own {
			continue
		}
		if _, copied := m.copies[dir]; !copied {
			dirs = append(dirs, dir)
		}
	}
	k.dirs = dirs
	return dirs
}

// HasPackage reports whether a folder holds a Go package of this kit.
func (k *Kit) HasPackage(dir string) bool {
	_, found := slices.BinarySearch(k.Dirs(), dir)
	return found
}

// Things other than packages that a project can ask for are written with one of these in front.
const (
	PartPrefix = "part:" // a part that the kit declares
	FilePrefix = "file:" // one file
)

// IsPackage reports whether something that was asked for is a package folder, and not a part or a file.
func IsPackage(asked string) bool {
	return !strings.HasPrefix(asked, PartPrefix) && !strings.HasPrefix(asked, FilePrefix)
}

// Find turns what a person typed into a package folder, a part or a file. It accepts a path from the kit's
// root, the same path without the trimmed folder, and an import path.
func (k *Kit) Find(name string) (string, error) {
	name = strings.TrimSuffix(strings.TrimPrefix(name, "./"), "/")
	if file := strings.TrimPrefix(name, FilePrefix); k.Has(file) {
		if path.Base(file) == "go.mod" || strings.HasSuffix(file, ".go") {
			return "", fmt.Errorf("%s belongs to a Go package, and packages are only copied whole. Ask for %s", file, path.Dir(file))
		}
		return FilePrefix + file, nil
	}
	if part, ok := strings.CutPrefix(name, PartPrefix); ok {
		if _, ok := k.Spec.Parts[part]; !ok {
			return "", fmt.Errorf("%s has no part %q at %s", k.Name, part, k.Version)
		}
		return name, nil
	}
	dirs := k.Dirs()
	candidates := []string{name, k.Spec.Trim + name}
	for _, m := range k.modules {
		if m.own && within(name, m.Path) {
			candidates = append(candidates, path.Join(m.Dir, below(name, m.Path)))
			break
		}
	}
	_, isPart := k.Spec.Parts[name]
	for _, candidate := range candidates {
		if k.HasPackage(candidate) {
			if isPart {
				return "", fmt.Errorf("%s has both a package and a part called %q. For the part, write part:%s", k.Name, name, name)
			}
			return candidate, nil
		}
	}
	if isPart {
		return PartPrefix + name, nil
	}
	return "", &UnknownPackageError{k.Name, k.Version, name, k.suggest(name, dirs)}
}

func (k *Kit) suggest(name string, dirs []string) string {
	short := make([]string, len(dirs))
	for i, dir := range dirs {
		short[i] = verify.TrimPath(k.Spec.Trim, dir)
	}
	return nearest(verify.TrimPath(k.Spec.Trim, name), slices.Concat(short, slices.Sorted(maps.Keys(k.Spec.Parts))))
}

// Part lists the files of a part.
func (k *Kit) Part(name string) ([]string, error) {
	files := []string{}
	for _, pattern := range k.Spec.Parts[name] {
		found := false
		for _, file := range k.sorted {
			if !match(pattern, file) {
				continue
			}
			found = true
			if strings.HasSuffix(file, ".go") || path.Base(file) == "go.mod" {
				return nil, fmt.Errorf("the part %q of %s holds %s. Parts are for files that are not Go. Ask for the package instead", name, k.Name, file)
			}
			files = append(files, file)
		}
		if !found {
			return nil, fmt.Errorf("the part %q of %s names %q, which matches no file at %s", name, k.Name, pattern, k.Version)
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// Package reads the package in a folder.
func (k *Kit) Package(dir string) (*Package, error) {
	if p := k.packages[dir]; p != nil {
		return p, nil
	}
	names := k.goFiles(dir)
	m := k.ModuleOf(dir)
	if len(names) == 0 || m == nil {
		return nil, &UnknownPackageError{k.Name, k.Version, dir, k.suggest(dir, k.Dirs())}
	}
	if skipped(dir) {
		return nil, fmt.Errorf("%s of %s is test data or in another folder that Go leaves out of a module, so slipstock does not copy it as a package", dir, k.Name)
	}
	if err := k.Preload(names); err != nil {
		return nil, err
	}
	p := &Package{Dir: dir, module: m, Import: path.Join(m.Path, below(dir, m.Dir))}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			p.Tests = append(p.Tests, name)
			continue
		}
		data, err := k.Read(name)
		if err != nil {
			return nil, err
		}
		source, err := parse(name, data)
		if err != nil {
			return nil, err
		}
		if source.ignored {
			continue
		}
		p.Files = append(p.Files, name)
		p.Lines += bytes.Count(data, []byte("\n"))
		p.Name = source.file.Name.Name
		if text := source.file.Doc.Text(); text != "" && p.Purpose == "" {
			p.Purpose = purpose(text, p.Name)
		}
		if err := k.follow(p, name, source); err != nil {
			return nil, err
		}
	}
	if len(p.Files) == 0 {
		return nil, fmt.Errorf("%s of %s has only tests or files that no build includes", dir, k.Name)
	}
	for _, name := range k.folders[dir] {
		if base := path.Base(name); slices.Contains(nativeKinds, path.Ext(name)) && base[0] != '.' && base[0] != '_' {
			p.Files = append(p.Files, name)
		}
	}
	if err := k.includes(p); err != nil {
		return nil, err
	}
	slices.Sort(p.Files)
	p.Files = slices.Compact(p.Files)
	k.packages[dir] = p
	return p, nil
}

// follow records what one Go file imports and embeds.
func (k *Kit) follow(p *Package, name string, source *source) error {
	for _, importPath := range source.imports {
		edge, ok, err := k.Resolve(importPath, p.Dir)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if ok && edge.To != (Node{k.Name, p.Dir}) {
			edge.File = name
			p.Edges = append(p.Edges, edge)
		}
	}
	files, err := k.embedded(p.Dir, source.embeds)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	p.Files = append(p.Files, files...)
	files, err = k.cgoFiles(p.Dir, source.cgo)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	p.Files = append(p.Files, files...)
	return nil
}

// Resolve finds what an import path means in a folder of the kit. It returns false for the standard library.
func (k *Kit) Resolve(importPath, from string) (Edge, bool, error) {
	edge := Edge{Import: importPath}
	if importPath == "C" || importPath == "unsafe" {
		return edge, false, nil
	}
	if strings.HasPrefix(importPath, "./") || strings.HasPrefix(importPath, "../") {
		return edge, false, fmt.Errorf("it imports %q by a relative path, which modules do not allow", importPath)
	}
	var owner *Module
	for _, m := range k.modules {
		// The module nearest the root comes last, and it wins over a template or an example with the same path.
		if within(importPath, m.Path) && (owner == nil || len(m.Path) >= len(owner.Path)) {
			owner = m
		}
	}
	if owner != nil {
		dir := path.Join(owner.Dir, below(importPath, owner.Path))
		if node, copied := owner.copies[dir]; copied {
			edge.To, edge.Hint = node, owner.lock[node.Kit].Revision
			return edge, true, nil
		}
		if owner.own {
			edge.To = Node{k.Name, dir}
			return edge, true, nil
		}
	}
	if first, _, _ := strings.Cut(importPath, "/"); !strings.Contains(first, ".") {
		return edge, false, nil
	}
	if name, root := k.registry.byModule(importPath, k.Name); name != "" {
		// Go requires a nested module's path to follow its folder, so the import path gives the folder.
		edge.To = Node{name, path.Join(".", below(importPath, root))}
		if owner != nil {
			if stamp := path.Join(owner.Dir, ".vendor-commit"); k.Has(stamp) {
				data, err := k.Read(stamp)
				if err != nil {
					return edge, false, err
				}
				edge.Hint = strings.TrimSpace(string(data))
			}
		}
		if edge.Hint == "" {
			_, version := k.Requirement(importPath, from)
			if revision, err := module.PseudoVersionRev(version); err == nil && strings.Trim(revision, "0") != "" {
				edge.Hint = revision
			}
		}
		edge.Module = root
		return edge, true, nil
	}
	if owner != nil && sameOwner(owner.Path, k.Module) && !k.registry.outside[owner.Path] {
		return edge, false, fmt.Errorf("%s carries a copy of %s, and packages of that kit must come from the kit itself. Say where it lives with: slipstock kit %s PATH-OR-URL", k.Name, owner.Path, path.Base(owner.Path))
	}
	edge.Module, _ = k.Requirement(importPath, from)
	return edge, true, nil
}

func sameOwner(a, b string) bool {
	left, right := strings.Split(a, "/"), strings.Split(b, "/")
	return len(left) >= 3 && len(right) >= 3 && left[0] == right[0] && left[1] == right[1]
}

// Requirement returns the outside module that provides an import, with the version the kit is built with.
func (k *Kit) Requirement(importPath, from string) (modulePath, version string) {
	search := func(m *Module) {
		if m == nil {
			return
		}
		for _, r := range m.file.Require {
			if within(importPath, r.Mod.Path) && len(r.Mod.Path) > len(modulePath) {
				modulePath, version = r.Mod.Path, r.Mod.Version
			}
		}
	}
	if search(k.ModuleOf(from)); modulePath == "" {
		search(k.modules[len(k.modules)-1])
	}
	if modulePath == "" {
		return importPath, ""
	}
	return modulePath, version
}

// Replaced says how the kit swaps an outside module for something else. Go ignores that for everyone who uses
// the kit, so a project gets the published module.
func (k *Kit) Replaced(modulePath, from string) string {
	if m := k.ModuleOf(from); m != nil {
		for _, r := range m.file.Replace {
			if r.Old.Path == modulePath {
				return strings.TrimSpace(r.New.Path + " " + r.New.Version)
			}
		}
	}
	return ""
}

// ImportPath returns how code in a folder of this kit imports a package.
func (k *Kit) ImportPath(to Node, from string) string {
	if to.Kit != k.Name {
		if m := k.ModuleOf(from); m != nil {
			for dir, node := range m.copies {
				if node == to {
					return path.Join(m.Path, below(dir, m.Dir))
				}
			}
		}
		return path.Join(k.registry.module(to.Kit), to.Dir)
	}
	m := k.ModuleOf(to.Dir)
	if m == nil {
		return path.Join(k.Module, to.Dir)
	}
	return path.Join(m.Path, below(to.Dir, m.Dir))
}

// The part after the first word is short on purpose. License files are copied without asking the kit's owner, so
// a file such as license-keys-2024.json must not look like one.
var licenseName = regexp.MustCompile(`(?i)^(licen[sc]e|copying|notice)([.-](md|txt|rst|html|mit|isc|apache|bsd|clause|a?gpl|l?gpl|lesser|mpl|epl|ofl|fsl|alv2|cc0?|by|sa|zlib|unlicense|v?\d+))*$`)

// IsLicense reports whether a file of that name holds a license.
func IsLicense(name string) bool {
	return licenseName.MatchString(name) && !strings.HasPrefix(strings.ToLower(name), "notice")
}

// Licenses lists the license files that cover the given files: those next to them and in every folder above. When the
// kit's owner says that the nearest license counts, the folders above one with a license of its own are left out.
func (k *Kit) Licenses(files []string) []string {
	found := map[string]bool{}
	seen := map[string]bool{}
	for _, name := range files {
		for dir := path.Dir(name); !seen[dir]; dir = path.Dir(dir) {
			seen[dir] = true
			own := false
			for _, name := range k.folders[dir] {
				if licenseName.MatchString(path.Base(name)) && k.files[name].mode != "120000" {
					found[name] = true
					own = own || IsLicense(path.Base(name))
				}
			}
			if own && k.owner.License == "nearest" {
				break
			}
		}
	}
	return slices.Sorted(maps.Keys(found))
}

type source struct {
	file    *ast.File
	imports []string
	embeds  []string
	cgo     []string // the C text above import "C"
	ignored bool     // no build includes the file
}

func parse(name string, data []byte) (*source, error) {
	f, err := parser.ParseFile(token.NewFileSet(), name, data, parser.ImportsOnly|parser.ParseComments)
	if err != nil {
		return nil, err
	}
	s := &source{file: f, ignored: f.Name.Name == "documentation"}
	for _, group := range f.Comments {
		for _, comment := range group.List {
			if comment.Pos() < f.Package && constraint.IsGoBuild(comment.Text) {
				expr, err := constraint.Parse(comment.Text)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", name, err)
				}
				s.ignored = s.ignored || !possible(expr, true)
			}
		}
	}
	embeds := false
	for _, decl := range f.Decls {
		decl, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range decl.Specs {
			spec, ok := spec.(*ast.ImportSpec)
			if !ok {
				continue
			}
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			s.imports = append(s.imports, importPath)
			embeds = embeds || importPath == "embed"
			if importPath == "C" {
				s.cgo = append(s.cgo, decl.Doc.Text(), spec.Doc.Text())
				for _, doc := range []*ast.CommentGroup{decl.Doc, spec.Doc} {
					if doc != nil {
						for _, comment := range doc.List {
							s.cgo = append(s.cgo, comment.Text)
						}
					}
				}
			}
		}
	}
	if embeds {
		full, err := parser.ParseFile(token.NewFileSet(), name, data, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, group := range full.Comments {
			for _, comment := range group.List {
				rest, ok := strings.CutPrefix(comment.Text, "//go:embed")
				if !ok || rest == "" || !strings.ContainsAny(rest[:1], " \t") {
					continue
				}
				patterns, err := embedPatterns(rest)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", name, err)
				}
				s.embeds = append(s.embeds, patterns...)
			}
		}
	}
	return s, nil
}

// possible reports whether some build could give the expression the value want. The tag "ignore" is never
// set, which is how people keep a program out of every build.
func possible(expr constraint.Expr, want bool) bool {
	switch expr := expr.(type) {
	case *constraint.TagExpr:
		return !want || expr.Tag != "ignore"
	case *constraint.NotExpr:
		return possible(expr.X, !want)
	case *constraint.AndExpr:
		if want {
			return possible(expr.X, true) && possible(expr.Y, true)
		}
		return possible(expr.X, false) || possible(expr.Y, false)
	case *constraint.OrExpr:
		if want {
			return possible(expr.X, true) || possible(expr.Y, true)
		}
		return possible(expr.X, false) && possible(expr.Y, false)
	}
	return true
}

// purpose is the first sentence of a package comment without its opening words.
func purpose(text, name string) string {
	line := new(doc.Package).Synopsis(text)
	line = strings.TrimSpace(strings.TrimPrefix(line, "Package "+name))
	if line == "" {
		return ""
	}
	return strings.ToUpper(line[:1]) + line[1:]
}

// Nearest suggests a package for a name that the kit does not have, or returns nothing.
func (k *Kit) Nearest(dir string) string { return k.suggest(dir, k.Dirs()) }

// PartNames lists the parts that the kit declares.
func (k *Kit) PartNames() []string { return slices.Sorted(maps.Keys(k.Spec.Parts)) }
