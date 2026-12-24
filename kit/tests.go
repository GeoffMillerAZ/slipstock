package kit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strings"
)

// Left is a test file that is not copied, and the reason.
type Left struct {
	File  string `json:"file"`
	Why   string `json:"why"`
	Take  string `json:"take,omitempty"` // the kit and package to get, which would meet what the test needs
	Needs *Node  `json:"-"`              // the package of a kit that the test imports and the project lacks
}

// TestFiles are the tests of one package.
type TestFiles struct {
	Files []string // test files, what they embed, and the package's testdata
	Edges []Edge
	Left  []Left
}

// TestsOf chooses the tests of a package that can be built in a project that has the packages for which have
// is true. A test that needs another package stays behind, and so does a test that uses something declared
// in a file that stays behind.
func (k *Kit) TestsOf(p *Package, have func(Node) bool) (*TestFiles, error) {
	type candidate struct {
		name     string
		pkg      string
		edges    []Edge
		files    []string
		declares map[string]bool
		uses     map[string]bool
		why      string
		needs    *Node // the first package of a kit that is missing
	}
	result := &TestFiles{}
	if err := k.Preload(p.Tests); err != nil {
		return nil, err
	}
	candidates := []*candidate{}
	for _, name := range p.Tests {
		c := &candidate{name: name, declares: map[string]bool{}, uses: map[string]bool{}}
		candidates = append(candidates, c)
		data, err := k.Read(name)
		if err != nil {
			c.why = err.Error()
			continue
		}
		source, err := parse(name, data)
		if err != nil {
			c.why = err.Error()
			continue
		}
		if source.ignored {
			c.why = "no build includes it"
			continue
		}
		c.pkg = source.file.Name.Name
		for _, importPath := range source.imports {
			edge, ok, err := k.Resolve(importPath, p.Dir)
			if err != nil {
				c.why = err.Error()
				break
			}
			if !ok || edge.To == (Node{k.Name, p.Dir}) {
				continue
			}
			if edge.Kit() && !have(edge.To) {
				c.why, c.needs = "it needs "+edge.To.String(), &edge.To
				break
			}
			c.edges = append(c.edges, edge)
		}
		if c.files, err = k.embedded(p.Dir, source.embeds); err != nil && c.why == "" {
			c.why = err.Error()
		}
		full, err := parser.ParseFile(token.NewFileSet(), name, data, parser.SkipObjectResolution)
		if err != nil {
			c.why = err.Error()
			continue
		}
		for _, decl := range full.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				c.declares[decl.Name.Name] = true
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					switch spec := spec.(type) {
					case *ast.TypeSpec:
						c.declares[spec.Name.Name] = true
					case *ast.ValueSpec:
						for _, name := range spec.Names {
							c.declares[name.Name] = true
						}
					}
				}
			}
		}
		delete(c.declares, "_")
		delete(c.declares, "init")
		ast.Inspect(full, func(node ast.Node) bool {
			if ident, ok := node.(*ast.Ident); ok {
				c.uses[ident.Name] = true
			}
			return true
		})
	}
	for changed := true; changed; {
		changed = false
		for _, c := range candidates {
			if c.why != "" {
				continue
			}
			for _, left := range candidates {
				// The outer test package uses what files of the inner one export for it.
				if left.why == "" || left.pkg != c.pkg && left.pkg+"_test" != c.pkg {
					continue
				}
				for name := range left.declares {
					if c.uses[name] && !c.declares[name] {
						c.why = "it uses " + name + " from " + path.Base(left.name) + ", which stays behind"
						changed = true
						break
					}
				}
				if c.why != "" {
					break
				}
			}
		}
	}
	kept := false
	for _, c := range candidates {
		if c.why != "" {
			result.Left = append(result.Left, Left{File: c.name, Why: c.why, Needs: c.needs})
			continue
		}
		kept = true
		result.Files = append(append(result.Files, c.name), c.files...)
		result.Edges = append(result.Edges, c.edges...)
	}
	if kept {
		for _, name := range k.under(path.Join(p.Dir, "testdata")) {
			if k.files[name].mode == "120000" {
				result.Left = append(result.Left, Left{File: name, Why: "links are not copied"})
				continue
			}
			result.Files = append(result.Files, name)
		}
	}
	slices.Sort(result.Files)
	result.Files = slices.Compact(result.Files)
	slices.SortFunc(result.Left, func(a, b Left) int { return strings.Compare(a.File, b.File) })
	return result, nil
}
