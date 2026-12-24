package project

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/geoffmilleraz/slipstock/kit"
	"github.com/geoffmilleraz/slipstock/verify"
)

const historyNote = "the history of this project still shows every copy that was ever committed. slipstock cannot take that back"

// Shown says how much of a kit the copies in a project show to whoever can read it.
type Shown struct {
	Kit        string   `json:"kit"`
	Version    string   `json:"version"`
	Dir        string   `json:"dir"`
	Packages   []string `json:"packages"`
	Lines      int      `json:"lines"`      // lines of Go in them, without tests
	OfPackages int      `json:"ofPackages"` // how many the kit has, or 0 when the kit cannot be read here
	OfLines    int      `json:"ofLines"`
	New        []string `json:"new"` // the packages that this change adds
	Problem    string   `json:"problem,omitempty"`
}

// packages lists the kit's package folders that have copies.
func packages(entry verify.Kit) []string {
	dirs := map[string]bool{}
	for file := range entry.Files {
		if strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
			dirs[path.Dir(file)] = true
		}
	}
	return sortedKeys(dirs)
}

func show(name string, src *kit.Kit, entry verify.Kit) (Shown, error) {
	s := Shown{Kit: name, Version: entry.Version, Dir: entry.Dir, Packages: packages(entry), New: []string{}}
	if src == nil {
		return s, nil
	}
	// Test data can hold Go files too. The kit does not count those folders as packages.
	s.Packages = slices.DeleteFunc(s.Packages, func(dir string) bool { return !src.HasPackage(dir) })
	var err error
	if s.OfPackages, s.OfLines, err = src.Size(); err != nil {
		return s, err
	}
	for _, dir := range s.Packages {
		lines, err := src.Lines(dir)
		if err != nil {
			return s, err
		}
		s.Lines += lines
	}
	return s, nil
}

// Shown says what the project shows of a kit, or of every kit when the name is empty.
func (p *Project) Shown(name string) ([]Shown, error) {
	if name != "" {
		if _, ok := p.Lock.Kits[name]; !ok {
			return nil, fmt.Errorf("this project has no copies from %s", name)
		}
	}
	all := []Shown{}
	for _, kitName := range sortedKeys(p.Lock.Kits) {
		if name != "" && name != kitName {
			continue
		}
		entry := p.Lock.Kits[kitName]
		src, loadErr := p.registry.Load(kitName, entry.Revision)
		if loadErr != nil {
			src = nil
		}
		s, err := show(kitName, src, entry)
		if err != nil {
			return nil, err
		}
		if loadErr != nil {
			s.Problem = loadErr.Error()
		}
		all = append(all, s)
	}
	return all, nil
}
