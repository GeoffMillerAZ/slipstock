// Package repotest builds real repositories and projects in temporary folders for tests.
package repotest

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Home points every setting that slipstock and git read at an empty folder.
func Home(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("SLIPSTOCK_KITS", "")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return home
}

// Files writes files below root. The content "-" removes a file, and "link:x" makes a link to x.
func Files(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if content == "-" {
			if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(name))); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, content := range files {
		if content == "-" {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(name))
		err := os.MkdirAll(filepath.Dir(full), 0o755)
		if err == nil {
			if target, ok := strings.CutPrefix(content, "link:"); ok {
				err = os.Symlink(target, full)
			} else {
				err = os.WriteFile(full, []byte(content), 0o644)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Kit makes a git repository with one commit.
func Kit(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	Git(t, root, "init", "-q", "-b", "main")
	Commit(t, root, files)
	return root
}

// Commit changes files and commits them. It returns the full hash.
func Commit(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	Files(t, root, files)
	Git(t, root, "add", "-A")
	Git(t, root, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "change")
	return Git(t, root, "rev-parse", "HEAD")
}

// Git runs git and returns its trimmed output.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// Project makes a Go module with the given files.
func Project(t *testing.T, module string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	Files(t, root, map[string]string{"go.mod": "module " + module + "\n\ngo 1.26\n"})
	Files(t, root, files)
	return root
}

// Snapshot reads every file below root.
func Snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() && entry.Name() == ".git" {
			if err == nil {
				return fs.SkipDir
			}
			return err
		}
		if entry.Type().IsRegular() {
			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, name)
			files[filepath.ToSlash(rel)] = string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Read returns one file's content.
func Read(t *testing.T, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// GoBuild compiles and vets every package of a module, with tests, and without the network.
func GoBuild(t *testing.T, root string) {
	t.Helper()
	cmd := exec.Command("go", "vet", "./...")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the project does not build: %v\n%s", err, out)
	}
}

// GoTest runs all tests of a module without the network.
func GoTest(t *testing.T, root string) {
	t.Helper()
	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the project's tests fail: %v\n%s", err, out)
	}
}
