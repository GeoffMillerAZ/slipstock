package kit

import (
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

// Root is a package to start from and the reason it is wanted.
type Root struct {
	Node
	Why string
}

// Step is a package that was reached, and the step that led to it.
type Step struct {
	Node
	Why     string // why the walk started here, when From is nil
	From    *Step
	Package *Package // nil when the walk did not read the package's kit
}

// Chain lists the packages from the start of the walk to this step.
func (s *Step) Chain() []string {
	chain := []string{}
	for at := s; at != nil; at = at.From {
		chain = append(chain, at.Node.String())
		if at.From == nil && at.Why != "" {
			chain = append(chain, at.Why)
		}
	}
	slices.Reverse(chain)
	return chain
}

// Need is a module from outside the kits.
type Need struct {
	Module  string `json:"module"`
	Version string `json:"version,omitempty"`
	For     string `json:"for"` // one package that imports it
}

// Closure is everything that a set of packages needs.
type Closure struct {
	Steps []*Step // the shortest chains first
	Needs map[string]Need
	Found map[Node]*Step
}

// Walk follows imports from the roots. kitOf returns the kit to read a package from. When it returns nil,
// the package is recorded and its own imports are not followed.
func Walk(roots []Root, kitOf func(to Node, hint string, from *Step) (*Kit, error)) (*Closure, error) {
	c := &Closure{Needs: map[string]Need{}, Found: map[Node]*Step{}}
	type visit struct {
		step *Step
		hint string
	}
	queue := []visit{}
	push := func(step *Step, hint string) {
		if c.Found[step.Node] == nil {
			c.Found[step.Node] = step
			c.Steps = append(c.Steps, step)
			queue = append(queue, visit{step, hint})
		}
	}
	for _, root := range roots {
		push(&Step{Node: root.Node, Why: root.Why}, "")
	}
	for len(queue) > 0 {
		// Reading a whole layer at once keeps the number of git processes small.
		layer := queue
		queue = nil
		sources := make([]*Kit, len(layer))
		files := map[*Kit][]string{}
		for i, v := range layer {
			k, err := kitOf(v.step.Node, v.hint, v.step.From)
			if err != nil {
				return nil, err
			}
			if sources[i] = k; k != nil {
				files[k] = append(files[k], k.goFiles(v.step.Dir)...)
			}
		}
		for k, names := range files {
			if err := k.Preload(names); err != nil {
				return nil, err
			}
		}
		for i, v := range layer {
			k := sources[i]
			if k == nil {
				continue
			}
			p, err := k.Package(v.step.Dir)
			if err != nil {
				return nil, &StepError{v.step, err}
			}
			v.step.Package = p
			for _, edge := range p.Edges {
				if edge.Kit() {
					push(&Step{Node: edge.To, From: v.step}, edge.Hint)
				} else {
					c.Need(k, edge.Import, p.Dir)
				}
			}
		}
	}
	return c, nil
}

// Need records the module that provides an import, keeping the newest version that any package asks for.
func (c *Closure) Need(k *Kit, importPath, dir string) {
	name, version := k.Requirement(importPath, dir)
	if old, ok := c.Needs[name]; !ok || semver.Compare(version, old.Version) > 0 {
		c.Needs[name] = Need{name, version, Node{k.Name, dir}.String()}
	}
}

// StepError says which chain of imports led to a problem.
type StepError struct {
	Step *Step
	Err  error
}

func (e *StepError) Error() string {
	text := e.Err.Error()
	if chain := e.Step.Chain(); len(chain) > 1 {
		text += "\nIt is reached through:"
		for _, link := range chain {
			text += "\n  " + link
		}
	}
	return text
}

func (e *StepError) Unwrap() error { return e.Err }

// Weight describes a package and what it brings along.
type Weight struct {
	Package  string   `json:"package"`
	Purpose  string   `json:"purpose,omitempty"`
	Packages int      `json:"packages"` // including the package itself
	Lines    int      `json:"lines"`    // lines of Go in all of them
	Modules  []string `json:"modules"`
	Kits     []string `json:"kits"`     // other kits that packages come from
	Public   bool     `json:"public"`   // whether a public project may take all of it
	Unlisted []string `json:"unlisted"` // for a listed package: what else the kit's owner would list under public
	Problem  string   `json:"problem,omitempty"`
}

// List describes every package that a project can import, and every part. Commands, internal packages and
// what no project may take are left out.
func (k *Kit) List() ([]Weight, error) {
	dirs := k.Dirs()
	names := []string{}
	for _, dir := range dirs {
		names = append(names, k.goFiles(dir)...)
	}
	if err := k.Preload(names); err != nil {
		return nil, err
	}
	weights := []Weight{}
	for _, dir := range dirs {
		if isInternal(dir) {
			continue
		}
		if _, refused := k.Never(dir); refused {
			continue
		}
		w := Weight{Package: dir, Modules: []string{}, Kits: []string{}, Unlisted: []string{}}
		p, err := k.Package(dir)
		if err != nil {
			w.Problem = err.Error()
			weights = append(weights, w)
			continue
		}
		if p.Name == "main" {
			continue
		}
		w.Purpose = p.Purpose
		closure, err := Walk([]Root{{Node: Node{k.Name, dir}}}, func(to Node, _ string, _ *Step) (*Kit, error) {
			if to.Kit != k.Name {
				return nil, nil
			}
			return k, nil
		})
		if err != nil {
			w.Problem = err.Error()
			weights = append(weights, w)
			continue
		}
		w.Public = true
		for _, step := range closure.Steps {
			if step.Package == nil {
				if !slices.Contains(w.Kits, step.Kit) {
					w.Kits = append(w.Kits, step.Kit)
				}
				continue
			}
			w.Packages++
			w.Lines += step.Package.Lines
			for _, file := range step.Package.Files {
				if pattern, refused := k.Never(file); refused {
					w.Problem = "nobody can take it, because " + file + " is covered by " + pattern + " under never"
				}
				if k.Public(file) {
					continue
				}
				w.Public = false
				// The owner opens a whole package, except for a file that lies outside its folder.
				add := file
				if step.Dir != "." && strings.HasPrefix(file, step.Dir+"/") {
					add = step.Dir
				}
				if !slices.Contains(w.Unlisted, add) {
					w.Unlisted = append(w.Unlisted, add)
				}
			}
		}
		// A package that is not listed at all is simply not public.
		if slices.Contains(w.Unlisted, dir) || !k.Public(dir) {
			w.Unlisted = []string{}
		}
		slices.Sort(w.Unlisted)
		for name := range closure.Needs {
			w.Modules = append(w.Modules, name)
		}
		slices.Sort(w.Modules)
		slices.Sort(w.Kits)
		weights = append(weights, w)
	}
	return weights, nil
}

func isInternal(dir string) bool {
	for part := range strings.SplitSeq(dir, "/") {
		if part == "internal" {
			return true
		}
	}
	return false
}
