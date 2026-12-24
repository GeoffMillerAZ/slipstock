package kit

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func embedPatterns(args string) ([]string, error) {
	patterns := []string{}
	for args = strings.TrimSpace(args); args != ""; args = strings.TrimSpace(args) {
		if args[0] == '"' || args[0] == '`' {
			quoted, err := strconv.QuotedPrefix(args)
			if err != nil {
				return nil, fmt.Errorf("bad //go:embed line: %w", err)
			}
			pattern, err := strconv.Unquote(quoted)
			if err != nil {
				return nil, err
			}
			patterns, args = append(patterns, pattern), args[len(quoted):]
			continue
		}
		end := strings.IndexAny(args, " \t")
		if end < 0 {
			end = len(args)
		}
		patterns, args = append(patterns, args[:end]), args[end:]
	}
	return patterns, nil
}

// embedded returns the files that //go:embed patterns name, by the rules of the go command: a folder brings
// everything in it except names that start with a dot or an underscore, unless the pattern starts with all:.
func (k *Kit) embedded(dir string, patterns []string) ([]string, error) {
	files := []string{}
	for _, pattern := range patterns {
		glob, all := strings.CutPrefix(pattern, "all:")
		if _, err := path.Match(glob, ""); err != nil {
			return nil, fmt.Errorf("bad //go:embed pattern %q", pattern)
		}
		size := strings.Count(glob, "/") + 1
		if glob == "." {
			size = 0
		}
		found := false
		for _, name := range k.under(dir) {
			rel := name
			if dir != "." {
				rel = name[len(dir)+1:]
			}
			parts := strings.Split(rel, "/")
			if len(parts) < size {
				continue
			}
			if size > 0 {
				if ok, _ := path.Match(glob, path.Join(parts[:size]...)); !ok {
					continue
				}
			}
			if k.otherModule(dir, parts) || !all && slices.ContainsFunc(parts[size:], func(part string) bool { return part[0] == '.' || part[0] == '_' }) {
				continue
			}
			if path.Base(name) == "go.mod" {
				return nil, fmt.Errorf("it embeds %s, and a copy of that would make its folder a module of its own, which the project could not import", name)
			}
			found = true
			files = append(files, name)
		}
		if !found {
			return nil, fmt.Errorf("it embeds %q, and no committed file matches that", pattern)
		}
	}
	return files, nil
}

// otherModule reports whether a file below dir belongs to a nested module.
func (k *Kit) otherModule(dir string, parts []string) bool {
	for i := 1; i < len(parts); i++ {
		if k.Has(path.Join(dir, path.Join(parts[:i]...), "go.mod")) {
			return true
		}
	}
	return false
}

var (
	include = regexp.MustCompile(`(?m)^\s*(?://)?\s*#\s*include\s+"([^"]+)"`)
	srcDir  = regexp.MustCompile(`\$\{SRCDIR\}/([\w./-]+)`)
)

// includes adds the headers that the package's C and assembly files take from other folders.
func (k *Kit) includes(p *Package) error {
	for i := 0; i < len(p.Files); i++ {
		name := p.Files[i]
		if ext := path.Ext(name); ext == ".go" || ext == ".syso" || !slices.Contains(nativeKinds, ext) {
			continue
		}
		data, err := k.Read(name)
		if err != nil {
			return err
		}
		for _, file := range k.included(path.Dir(name), string(data)) {
			if !slices.Contains(p.Files, file) {
				p.Files = append(p.Files, file)
			}
		}
	}
	return nil
}

func (k *Kit) included(dir, text string) []string {
	files := []string{}
	for _, m := range include.FindAllStringSubmatch(text, -1) {
		if name := path.Join(dir, m[1]); k.Has(name) {
			files = append(files, name)
		}
	}
	return files
}

// cgoFiles returns what the C text in a Go file refers to: included headers, and files or folders below ${SRCDIR}.
func (k *Kit) cgoFiles(dir string, texts []string) ([]string, error) {
	files := []string{}
	for _, text := range texts {
		files = append(files, k.included(dir, text)...)
		for _, m := range srcDir.FindAllStringSubmatch(text, -1) {
			name := path.Join(dir, m[1])
			if strings.HasPrefix(name, "../") {
				return nil, fmt.Errorf("its cgo settings name %s, which is outside the kit", m[0])
			}
			if k.Has(name) {
				files = append(files, name)
				continue
			}
			for _, file := range k.under(name) {
				if ext := path.Ext(file); ext != ".go" && path.Base(file) != "go.mod" {
					files = append(files, file)
				}
			}
		}
	}
	return files, nil
}
