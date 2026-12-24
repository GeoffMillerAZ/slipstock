package kit

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/geoffmilleraz/slipstock/internal/git"
	"github.com/geoffmilleraz/slipstock/verify"
)

// Registry knows where kits live on this machine and reads them.
type Registry struct {
	places  map[string]string
	saved   map[string]string
	config  string
	cache   string
	fetched map[string]bool
	kits    map[string]*Kit
	modules map[string]string
	outside map[string]bool
}

// NewRegistry returns a registry for the given kits, each a path or a URL. Copies of remote kits are kept in cache.
func NewRegistry(places map[string]string, cache string) *Registry {
	return &Registry{
		places: maps.Clone(places), saved: map[string]string{}, cache: cache,
		fetched: map[string]bool{}, kits: map[string]*Kit{}, modules: map[string]string{},
	}
}

// UserRegistry reads the person's own list of kits. SLIPSTOCK_KITS, as name=path,name=path, adds to it and wins over it.
func UserRegistry() (*Registry, error) {
	config, err := userDir("XDG_CONFIG_HOME", ".config")
	if err != nil {
		return nil, err
	}
	cache, err := userDir("XDG_CACHE_HOME", ".cache")
	if err != nil {
		return nil, err
	}
	r := NewRegistry(map[string]string{}, cache)
	r.config = filepath.Join(config, "kits.json")
	data, err := os.ReadFile(r.config)
	if err == nil {
		err = json.Unmarshal(data, &r.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", r.config, err)
	}
	maps.Copy(r.places, r.saved)
	for _, entry := range strings.Split(os.Getenv("SLIPSTOCK_KITS"), ",") {
		if entry = strings.TrimSpace(entry); entry == "" {
			continue
		}
		name, place, ok := strings.Cut(entry, "=")
		if !ok || !verify.ValidName(name) || place == "" {
			return nil, fmt.Errorf("SLIPSTOCK_KITS has %q. Write it as name=path,name=path", entry)
		}
		r.places[name] = place
	}
	return r, nil
}

func userDir(variable, fallback string) (string, error) {
	if dir := os.Getenv(variable); filepath.IsAbs(dir) {
		return filepath.Join(dir, "slipstock"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, fallback, "slipstock"), nil
}

// Names lists the known kits.
func (r *Registry) Names() []string { return slices.Sorted(maps.Keys(r.places)) }

// Place returns where a kit lives.
func (r *Registry) Place(name string) (string, bool) {
	place, ok := r.places[name]
	return place, ok
}

// Add records a kit in the person's configuration after checking that it can be read.
func (r *Registry) Add(name, place string) (*Kit, error) {
	if !verify.ValidName(name) {
		return nil, fmt.Errorf("%q cannot name a kit. Use letters, digits, dots and dashes", name)
	}
	if !remote(place) {
		full, err := filepath.Abs(place)
		if err != nil {
			return nil, err
		}
		place = full
	}
	old, had := r.places[name]
	r.places[name] = place
	loaded, err := r.Load(name, "")
	if err != nil {
		delete(r.places, name)
		if had {
			r.places[name] = old
		}
		return nil, err
	}
	r.saved[name] = place
	data, err := json.MarshalIndent(r.saved, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(r.config), 0o700); err != nil {
		return nil, err
	}
	next, err := os.CreateTemp(filepath.Dir(r.config), "kits-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(next.Name())
	_, err = next.Write(append(data, '\n'))
	if err := errors.Join(err, next.Close()); err != nil {
		return nil, err
	}
	return loaded, os.Rename(next.Name(), r.config)
}

func remote(place string) bool {
	if strings.Contains(place, "://") {
		return true
	}
	// The short form of ssh, user@host:path.
	head, _, ok := strings.Cut(place, ":")
	return ok && strings.Contains(head, "@") && !strings.Contains(head, "/")
}

// UnknownError means that this machine has no record of where a kit lives.
type UnknownError struct {
	Name  string
	Known []string
}

func (e *UnknownError) Error() string {
	text := fmt.Sprintf("no kit named %q is known on this machine. Say where it lives with: slipstock kit %s PATH-OR-URL", e.Name, e.Name)
	if best := nearest(e.Name, e.Known); best != "" {
		text = fmt.Sprintf("no kit named %q is known on this machine. Did you mean %q? Add a new one with: slipstock kit %s PATH-OR-URL", e.Name, best, e.Name)
	}
	return text
}

// repository returns a folder in which git can read the kit.
func (r *Registry) repository(name string) (string, error) {
	place, ok := r.places[name]
	if !ok {
		return "", &UnknownError{name, r.Names()}
	}
	if !remote(place) {
		// Git reads a bare repository or a checkout. A folder inside another repository is a mistake that git would hide.
		prefix, err := git.Run(place, nil, "rev-parse", "--show-prefix")
		if err != nil {
			return "", fmt.Errorf("kit %s should be a git checkout at %s, and git cannot read it there: %w. Correct it with: slipstock kit %s PATH-OR-URL", name, place, err, name)
		}
		if len(bytes.TrimSpace(prefix)) > 0 {
			return "", fmt.Errorf("kit %s is recorded at %s, which is a folder inside a repository. Record the repository itself with: slipstock kit %s PATH-OR-URL", name, place, name)
		}
		return place, nil
	}
	sum := sha256.Sum256([]byte(place))
	clone := filepath.Join(r.cache, fmt.Sprintf("%s-%x.git", name, sum[:8]))
	if _, err := os.Stat(clone); err == nil {
		return clone, nil
	}
	if err := os.MkdirAll(r.cache, 0o700); err != nil {
		return "", err
	}
	next, err := os.MkdirTemp(r.cache, "clone-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(next)
	if _, err := git.Run(r.cache, nil, "clone", "--bare", "--quiet", "--", place, next); err != nil {
		return "", fmt.Errorf("kit %s could not be cloned: %w", name, err)
	}
	// A project may still point at a commit that a forced push dropped, so nothing is ever cleaned up.
	if _, err := git.Run(next, nil, "config", "gc.auto", "0"); err != nil {
		return "", err
	}
	if err := os.Rename(next, clone); err != nil {
		if _, statErr := os.Stat(clone); statErr != nil {
			return "", err
		}
	}
	r.fetched[name] = true
	return clone, nil
}

// Refresh gets the newest commits of a remote kit. A public project needs them even for an old revision,
// because the kit's main branch decides what it may take.
func (r *Registry) Refresh(name string) error {
	dir, err := r.repository(name)
	if err != nil {
		return err
	}
	return r.fetch(name, dir)
}

func (r *Registry) fetch(name, dir string) error {
	if !remote(r.places[name]) || r.fetched[name] {
		return nil
	}
	r.fetched[name] = true
	const head = "refs/remotes/origin/HEAD"
	_, err := git.Run(dir, nil, "fetch", "--quiet", "--tags", "--force", "--prune", "--update-head-ok", "origin", "+refs/heads/*:refs/heads/*", "+HEAD:"+head)
	if err == nil {
		// The kit may have another main branch than when it was cloned.
		_, err = git.Run(dir, nil, "update-ref", "--no-deref", "HEAD", head)
	}
	if err != nil {
		return fmt.Errorf("kit %s could not be updated from its address: %w", name, err)
	}
	return nil
}

// Load reads a kit at a revision: a commit, a tag or a branch. An empty revision means the commit that is
// checked out, or the default branch of a remote kit.
func (r *Registry) Load(name, revision string) (*Kit, error) {
	dir, err := r.repository(name)
	if err != nil {
		return nil, err
	}
	if revision == "" || revision == "HEAD" {
		if err := r.fetch(name, dir); err != nil {
			return nil, err
		}
		revision = "HEAD"
	}
	commit, err := resolve(dir, revision)
	if err != nil || len(revision) != 40 && revision != "HEAD" && !r.fetched[name] {
		if fetchErr := r.fetch(name, dir); fetchErr != nil && err != nil {
			return nil, errors.Join(err, fetchErr)
		}
		commit, err = resolve(dir, revision)
	}
	if err != nil {
		return nil, fmt.Errorf("kit %s has no revision %q. Look at its history with: git -C %s log", name, revision, dir)
	}
	key := name + "@" + commit
	if kit := r.kits[key]; kit != nil {
		return kit, nil
	}
	kit, err := r.read(name, dir, commit)
	if err != nil {
		return nil, fmt.Errorf("kit %s at %s: %w", name, revision, err)
	}
	r.kits[key] = kit
	return kit, nil
}

func resolve(dir, revision string) (string, error) {
	out, err := git.Run(dir, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", revision+"^{commit}")
	return strings.TrimSpace(string(out)), err
}

// Checkout returns the folder in which people work on the kit. A kit that is known only by its address has none.
func (r *Registry) Checkout(name string) (string, bool) {
	place, ok := r.places[name]
	return place, ok && !remote(place)
}

// Uncommitted lists tracked files that were changed in a kit's checkout and are not part of any commit.
func (r *Registry) Uncommitted(name string) []string {
	dir, ok := r.Checkout(name)
	if !ok {
		return nil
	}
	out, err := git.Run(dir, nil, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=no")
	if err != nil {
		return nil
	}
	files := []string{}
	for _, entry := range strings.Split(string(out), "\x00") {
		if len(entry) > 3 {
			files = append(files, entry[3:])
		}
	}
	return files
}

// module returns the module path of a kit's root at its newest commit, or nothing when the kit cannot be read.
func (r *Registry) module(name string) string {
	if path, ok := r.modules[name]; ok {
		return path
	}
	r.modules[name] = ""
	if dir, err := r.repository(name); err == nil {
		if data, err := git.Run(dir, nil, "cat-file", "blob", "HEAD:go.mod"); err == nil {
			r.modules[name] = modfile.ModulePath(data)
		}
	}
	return r.modules[name]
}

// KeepAsModules names modules that a project requires in its go.mod. Their packages are not copied, even
// when the module is also a known kit.
func (r *Registry) KeepAsModules(paths []string) {
	r.outside = map[string]bool{}
	for _, path := range paths {
		r.outside[path] = true
	}
}

// byModule finds the kit, other than not, whose root module provides an import path.
func (r *Registry) byModule(importPath, not string) (name, module string) {
	for _, candidate := range r.Names() {
		if candidate == not {
			continue
		}
		if path := r.module(candidate); path != "" && !r.outside[path] && within(importPath, path) && len(path) > len(module) {
			name, module = candidate, path
		}
	}
	return name, module
}

// within reports whether a slash-separated path is base or lies below it.
func within(name, base string) bool {
	return name == base || strings.HasPrefix(name, base+"/")
}
