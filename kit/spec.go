package kit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
)

// SpecName is the file in which a kit says how it wants to be copied.
const SpecName = "slipstock.json"

// Spec is the content of slipstock.json. Every field is optional.
type Spec struct {
	// Name is what the kit is called, so every machine and project uses the same name.
	Name string `json:"name,omitempty"`
	// Trim is a leading folder that copies leave out, such as "lib/".
	Trim string `json:"trim,omitempty"`
	// Public lists what a public project may take. Without it a public project can take nothing.
	Public []string `json:"public,omitempty"`
	// Never lists files and folders that no project can take. It wins over Public.
	Never []string `json:"never,omitempty"`
	// License is "keep", which is the default, "nearest": a folder with a license file of its own is covered by that one
	// alone, or "project": copies carry the license of the project that takes them.
	License string `json:"license,omitempty"`
	// Parts names sets of files that are not a Go package.
	Parts map[string][]string `json:"parts,omitempty"`
}

func parseSpec(data []byte) (Spec, error) {
	var spec Spec
	decoder := json.NewDecoder(bytes.NewReader(data))
	// A misspelled "never" must not pass in silence.
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&spec); err != nil {
		return spec, fmt.Errorf("%s cannot be read: %w", SpecName, err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return spec, fmt.Errorf("%s has text after its closing brace, which would be ignored", SpecName)
	}
	if spec.Trim != "" {
		spec.Trim = strings.TrimSuffix(spec.Trim, "/") + "/"
		if clean := path.Clean(spec.Trim); clean+"/" != spec.Trim || strings.HasPrefix(clean, ".") || strings.HasPrefix(clean, "/") {
			return spec, fmt.Errorf("%s: trim must be a folder of the kit, not %q", SpecName, spec.Trim)
		}
	}
	switch spec.License {
	case "", "keep", "nearest", "project":
	default:
		return spec, fmt.Errorf("%s: license is keep, nearest or project, not %q", SpecName, spec.License)
	}
	for _, pattern := range spec.Never {
		if strings.HasPrefix(pattern, PartPrefix) {
			return spec, fmt.Errorf("%s: never lists files and folders, not %q. Write the patterns of that part", SpecName, pattern)
		}
	}
	patterns := slices.Concat(spec.Public, spec.Never)
	for name, part := range spec.Parts {
		if name == "" || strings.ContainsAny(name, "/:") {
			return spec, fmt.Errorf("%s: %q cannot name a part", SpecName, name)
		}
		patterns = append(patterns, part...)
	}
	for _, pattern := range patterns {
		if err := checkPattern(pattern); err != nil {
			return spec, fmt.Errorf("%s: %w", SpecName, err)
		}
	}
	return spec, nil
}

func checkPattern(pattern string) error {
	body := strings.TrimSuffix(strings.TrimSuffix(pattern, "..."), "/")
	if _, err := path.Match(body, ""); err != nil {
		return fmt.Errorf("bad pattern %q", pattern)
	}
	if body == "" || path.Clean(body) != body || strings.HasPrefix(body, "/") || strings.HasPrefix(body, "../") ||
		strings.Contains(body, "...") || strings.Contains(body, "**") {
		return fmt.Errorf("bad pattern %q. Write a path from the kit's root, such as internal/billing or data/*.json. A folder covers everything in it", pattern)
	}
	return nil
}

// matchFold is match without regard to upper and lower case, for patterns that keep something away.
func matchFold(pattern, name string) bool {
	return match(strings.ToLower(pattern), strings.ToLower(name))
}

// match reports whether a pattern covers a path. A pattern that covers a folder covers everything in it.
func match(pattern, name string) bool {
	pattern = strings.TrimSuffix(strings.TrimSuffix(pattern, "..."), "/")
	want, have := strings.Split(pattern, "/"), strings.Split(name, "/")
	if len(have) < len(want) {
		return false
	}
	for i := range want {
		if ok, _ := path.Match(want[i], have[i]); !ok {
			return false
		}
	}
	return true
}

func nearest(name string, candidates []string) string {
	best, cost := "", max(2, len(name)/3)+1
	for _, candidate := range candidates {
		if d := distance(name, candidate); d < cost {
			best, cost = candidate, d
		}
		// A package is often asked for by its last part only.
		if path.Base(candidate) == path.Base(name) && cost > 1 {
			best, cost = candidate, 1
		}
	}
	return best
}

func distance(a, b string) int {
	runes := []rune(b)
	row := make([]int, len(runes)+1)
	for i := range row {
		row[i] = i
	}
	for _, x := range a {
		previous := row[0]
		row[0]++
		for i, y := range runes {
			cost := previous
			if x != y {
				cost++
			}
			previous, row[i+1] = row[i+1], min(row[i]+1, row[i+1]+1, cost)
		}
	}
	return row[len(runes)]
}
