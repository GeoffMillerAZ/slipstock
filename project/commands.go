package project

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/geoffmilleraz/slipstock/kit"
	"github.com/geoffmilleraz/slipstock/verify"
)

// Get copies packages of a kit and everything of the kit that they need. Without a revision, a kit that is
// already in the project keeps its revision, except when no package is named: then it is updated.
func (p *Project) Get(kitName, revision string, packages []string, options GetOptions) (*Result, error) {
	release, err := p.begin(options.Options)
	if err != nil {
		return nil, err
	}
	defer release()
	pl, err := p.plan(options.Options)
	if err != nil {
		return nil, err
	}
	turnsPublic := options.Public && !pl.public
	pl.public = pl.public || options.Public
	if len(options.Allow) > 0 && !pl.public {
		return nil, problem("this project is not public, so its copies may show any text. If it should be public from now on, add -public")
	}
	for _, text := range options.Allow {
		if !slices.Contains(pl.allow, text) {
			pl.allow = append(slices.Clone(pl.allow), text)
		}
	}
	slices.Sort(pl.allow)
	if kitName != "" {
		if err := pl.want(kitName, revision, packages, options); err != nil {
			return nil, err
		}
	}
	if turnsPublic || kitName == "" {
		// The rules for a public project are the kit's, so every kit has to be read again.
		for _, name := range sortedKeys(p.Lock.Kits) {
			if pl.targets[name].whole {
				continue
			}
			if err := pl.want(name, p.Lock.Kits[name].Revision, nil, GetOptions{}); err != nil {
				return nil, err
			}
		}
	}
	if err := pl.walk(); err != nil {
		return nil, err
	}
	pl.stays()
	if turnsPublic {
		pl.note("this project is public from now on. To undo that, change \"public\": true to false in slipstock.lock")
	}
	return pl.finish()
}

// stays says why a package that was dropped is still copied.
func (pl *planner) stays() {
	for _, node := range pl.dropped {
		step := pl.closure.Found[node]
		if step == nil {
			continue
		}
		trim := pl.targets[node.Kit].entry.Trim
		why := ""
		if step.From != nil {
			why = verify.TrimPath(trim, step.From.Dir) + " needs it"
			if step.From.Kit != node.Kit {
				why = step.From.Kit + " " + why
			}
		} else if file, ok := strings.CutPrefix(step.Why, importedBy); ok {
			why = file + " imports it"
		} else {
			continue // The same command asked for it again.
		}
		pl.note("%s stays, because %s", verify.TrimPath(trim, node.Dir), why)
	}
}

func (pl *planner) want(name, revision string, packages []string, options GetOptions) error {
	had := pl.targets[name] != nil
	if had && revision == "" && len(packages) == 0 && !options.settings() {
		revision = "HEAD"
	}
	t, err := pl.start(name, revision, options.Dir)
	if err != nil {
		return err
	}
	if revision == "" || revision == "HEAD" {
		if files := pl.registry.Uncommitted(name); len(files) > 0 {
			pl.note("%s has changes that are not committed, for example in %s. Only committed files are copied", name, files[0])
		}
	}
	t.whole = true
	t.entry.Tests = t.entry.Tests || options.Tests
	asked := slices.Clone(t.entry.Asked)
	for _, name := range packages {
		if name, drop := strings.CutSuffix(name, "@none"); drop {
			at := slices.IndexFunc(asked, func(have string) bool {
				_, bare, _ := strings.Cut(have, ":")
				return have == name || bare == name || verify.TrimPath(t.entry.Trim, have) == name
			})
			if at >= 0 {
				pl.dropped = append(pl.dropped, kit.Node{Kit: t.name, Dir: asked[at]})
				asked = slices.Delete(asked, at, at+1)
				continue
			}
			// A package that came along can be named too. The answer then says why it is here.
			dir, ok := copiedPackage(t.old, name)
			if !ok {
				list := "Nothing of " + t.name + " is asked for by name"
				if len(t.entry.Asked) > 0 {
					list = "Asked for are: " + strings.Join(t.entry.Asked, ", ")
				}
				return fmt.Errorf("%s was not asked for, so it cannot be dropped. %s", name, list)
			}
			pl.dropped = append(pl.dropped, kit.Node{Kit: t.name, Dir: dir})
			continue
		}
		found, err := t.src.Find(name)
		if err != nil {
			return err
		}
		asked = append(asked, found)
	}
	slices.Sort(asked)
	asked = slices.Compact(asked)
	if len(asked) == 0 && !had {
		return problem("name at least one package of %s. See what there is with: slipstock list %s", name, name)
	}
	imported, err := pl.imported(t, false)
	if err != nil {
		return err
	}
	t.entry.Asked = nil
	for _, dir := range asked {
		file, isFile := strings.CutPrefix(dir, kit.FilePrefix)
		if t.src.HasPackage(dir) || !kit.IsPackage(dir) && (!isFile || t.src.Has(file)) {
			t.entry.Asked = append(t.entry.Asked, dir)
			if kit.IsPackage(dir) {
				t.roots = append(t.roots, kit.Root{Node: kit.Node{Kit: name, Dir: dir}, Why: "asked for"})
			}
			continue
		}
		if isFile {
			pl.note("%s is no longer in %s at %s, so its copy goes away. slipstock cannot see whether a script uses it", file, name, t.src.Version)
			continue
		}
		pl.note("%s is no longer in %s at %s. Nothing imports it, so its copy goes away", dir, name, t.src.Version)
	}
	t.roots = append(t.roots, imported...)
	return nil
}

// copiedPackage finds a copied package by its path in the kit or in the kit's folder.
func copiedPackage(entry verify.Kit, name string) (string, bool) {
	for rel, dir := range folders(entry) {
		if (name == rel || name == dir) && hasFolder(entry, dir) {
			return dir, true
		}
	}
	return "", false
}

func (o GetOptions) settings() bool {
	return o.Tests || o.Public || o.Dir != "" || len(o.Allow) > 0
}

const importedBy = "imported by "

// imported lists the packages of a kit that other code of the project imports. Files that were edited or
// added inside the kit's folder count as the project's code. With onlyProject, unchanged copies of other
// kits do not count, because the walk follows those.
func (pl *planner) imported(t *target, onlyProject bool) ([]kit.Root, error) {
	entries := map[string]verify.Kit{t.name: t.entry}
	roots, missing := []kit.Root{}, []string{}
	seen := map[string]int{}
	inside := func(file string) bool { return strings.HasPrefix(file, t.entry.Dir+"/") }
	for _, u := range pl.uses {
		if u.copied == t.name || onlyProject && u.copied != "" {
			continue
		}
		_, rel, ok := pl.place(entries, u.path)
		if !ok {
			continue
		}
		dir := t.folder(t.src, rel)
		if !t.src.HasPackage(dir) {
			// A package that somebody wrote inside the kit's folder is theirs.
			if _, copied := folders(t.old)[rel]; !copied && pl.hasGo(t.entry.Dir+"/"+rel) {
				continue
			}
			text := u.file + " imports " + u.path + ", and " + (&kit.UnknownPackageError{Kit: t.name, Version: t.src.Version, Dir: dir, Nearest: t.src.Nearest(dir)}).Error()
			missing = append(missing, text)
			continue
		}
		root := kit.Root{Node: kit.Node{Kit: t.name, Dir: dir}, Why: importedBy + u.file}
		if at, ok := seen[dir]; !ok {
			seen[dir] = len(roots)
			roots = append(roots, root)
		} else if inside(strings.TrimPrefix(roots[at].Why, importedBy)) && !inside(u.file) {
			roots[at] = root // The project's own code is the better reason.
		}
	}
	if len(missing) > 0 {
		return nil, problem("nothing was changed, because the project uses packages that the kit does not have at this revision:\n  %s\nChange those imports to the package that replaces it and run the command again. The new package is copied then.", strings.Join(missing, "\n  "))
	}
	return roots, nil
}

// Tidy makes the copies match what the project imports, at the revisions in the lock.
func (p *Project) Tidy(options Options) (*Result, error) {
	release, err := p.begin(options)
	if err != nil {
		return nil, err
	}
	defer release()
	if !p.exists {
		return nil, verify.ErrNoLock
	}
	pl, err := p.plan(options)
	if err != nil {
		return nil, err
	}
	for _, name := range sortedKeys(p.Lock.Kits) {
		t, err := pl.start(name, "", "")
		if err != nil {
			return nil, err
		}
		t.whole = true
	}
	tested := map[string]bool{} // what the copied tests import
	for _, u := range pl.uses {
		if u.copied != "" && strings.HasSuffix(u.file, "_test.go") {
			tested[u.path] = true
		}
	}
	for _, name := range sortedKeys(p.Lock.Kits) {
		t := pl.targets[name]
		if t.roots, err = pl.imported(t, true); err != nil {
			return nil, err
		}
		asked := []string{}
		for _, root := range t.roots {
			if file := strings.TrimPrefix(root.Why, importedBy); !strings.HasPrefix(file, t.entry.Dir+"/") {
				asked = append(asked, root.Dir)
			}
		}
		for _, dir := range t.old.Asked {
			if !kit.IsPackage(dir) {
				asked = append(asked, dir)
				continue
			}
			// Nothing can import a command, so asking for it is its only use. A package that only the kit's tests
			// use stays when it was asked for, because otherwise those tests would have to go.
			found, err := t.src.Package(dir)
			if err == nil && (found.Name == "main" || tested[pl.Module+"/"+t.entry.Path(dir)]) && !slices.Contains(asked, dir) {
				asked = append(asked, dir)
				t.roots = append(t.roots, kit.Root{Node: kit.Node{Kit: name, Dir: dir}, Why: "asked for"})
			}
		}
		t.entry.Asked = asked
	}
	if err := pl.walk(); err != nil {
		return nil, err
	}
	return pl.finish()
}

func (p *Project) hasGo(dir string) bool {
	matches, _ := filepath.Glob(filepath.Join(p.file(dir), "*.go"))
	return len(matches) > 0
}

// Link is one step in the answer of Why.
type Link struct {
	Package string `json:"package"`
	Kit     string `json:"kit,omitempty"`
}

// Why returns the shortest chain of imports from the project's own code to a package. The package can be
// named by its import path, its folder in the project, or its path in the kit. It also accepts an outside
// module. It reads only the project.
func (p *Project) Why(name string) ([]Link, error) {
	uses, err := p.uses()
	if err != nil {
		return nil, err
	}
	name = strings.TrimSuffix(strings.TrimPrefix(name, "./"), "/")
	wanted := map[string]bool{name: true, p.Module + "/" + name: true}
	owner := map[string]string{}
	for kitName, entry := range p.Lock.Kits {
		for rel, dir := range folders(entry) {
			full := path.Join(p.Module, entry.Dir, rel)
			owner[full] = kitName
			if name == dir || name == rel || name == kitName+"/"+rel || strings.HasSuffix(dir, "/"+name) {
				wanted[full] = true
			}
		}
	}
	matches := func(importPath string) bool {
		// An import path with a dot in its first part can also name a module and everything in it.
		first, _, _ := strings.Cut(name, "/")
		return wanted[importPath] || strings.Contains(first, ".") && !strings.HasPrefix(name, p.Module) && strings.HasPrefix(importPath, name+"/")
	}
	imports := map[string][]string{}
	from := map[string]string{}
	queue := []string{}
	for _, u := range uses {
		if strings.HasSuffix(u.file, "_test.go") && owner[path.Join(p.Module, path.Dir(u.file))] != "" {
			continue // The kit's tests bring nothing along.
		}
		at := path.Join(p.Module, path.Dir(u.file))
		imports[at] = append(imports[at], u.path)
	}
	for _, at := range sortedKeys(imports) {
		if owner[at] == "" {
			from[at] = ""
			queue = append(queue, at)
		}
	}
	chain := func(at string) []Link {
		links := []Link{}
		for ; at != ""; at = from[at] {
			links = append(links, Link{at, owner[at]})
		}
		slices.Reverse(links)
		return links
	}
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		for _, next := range imports[at] {
			if _, seen := from[next]; seen {
				continue
			}
			from[next] = at
			if matches(next) {
				return chain(next), nil
			}
			queue = append(queue, next)
		}
	}
	for full := range wanted {
		if kitName := owner[full]; kitName != "" {
			return nil, problem("%s is copied from %s, and nothing in the project imports it. Remove what is not used with: slipstock tidy", full, kitName)
		}
	}
	return nil, problem("nothing in this project brings in %s", name)
}
