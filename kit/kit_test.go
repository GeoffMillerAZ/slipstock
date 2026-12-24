package kit_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/geoffmilleraz/slipstock/internal/repotest"
	"github.com/geoffmilleraz/slipstock/kit"
)

func load(t *testing.T, files map[string]string) *kit.Kit {
	t.Helper()
	repotest.Home(t)
	k, err := kit.NewRegistry(map[string]string{"tools": repotest.Kit(t, files)}, t.TempDir()).Load("tools", "")
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func closure(t *testing.T, k *kit.Kit, dir string) (dirs, files, modules []string) {
	t.Helper()
	c, err := kit.Walk([]kit.Root{{Node: kit.Node{Kit: k.Name, Dir: dir}}}, func(kit.Node, string, *kit.Step) (*kit.Kit, error) { return k, nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range c.Steps {
		dirs = append(dirs, step.Dir)
		files = append(files, step.Package.Files...)
	}
	slices.Sort(dirs)
	slices.Sort(files)
	return dirs, files, slices.Sorted(maps.Keys(c.Needs))
}

func same(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func TestClosureCoversAllPlatformsAndLeavesOutWhatNoBuildUses(t *testing.T) {
	k := load(t, map[string]string{
		"go.mod":            "module example.com/o/tools\ngo 1.26\nrequire example.net/lib v1.2.0\n",
		"a/a.go":            "// Package a does things. More.\npackage a\nimport \"fmt\"\nvar _ = fmt.Sprint\n",
		"a/a_windows.go":    "package a\nimport _ \"example.com/o/tools/win\"\n",
		"a/a_tagged.go":     "//go:build special && !linux\n\npackage a\nimport _ \"example.com/o/tools/tagged\"\n",
		"a/gen.go":          "//go:build ignore\n\npackage main\nimport _ \"example.com/o/tools/generator\"\n",
		"a/a_test.go":       "package a\nimport _ \"example.com/o/tools/testhelp\"\n",
		"a/_draft.go":       "package a\nimport _ \"example.com/o/tools/nowhere\"\n",
		"win/w.go":          "package win\nimport _ \"example.net/lib/sub\"\n",
		"tagged/t.go":       "package tagged\n",
		"generator/g.go":    "package generator\n",
		"testhelp/h.go":     "package testhelp\n",
		"unrelated/u.go":    "package unrelated\n",
		"a/testdata/x/x.go": "package broken {",
	})
	dirs, files, modules := closure(t, k, "a")
	same(t, "packages", dirs, "a", "tagged", "win")
	same(t, "files", files, "a/a.go", "a/a_tagged.go", "a/a_windows.go", "tagged/t.go", "win/w.go")
	same(t, "modules", modules, "example.net/lib")
	if p, _ := k.Package("a"); p.Purpose != "Does things." {
		t.Errorf("purpose %q", p.Purpose)
	}
}

func TestEmbeddedFilesFollowTheRulesOfGo(t *testing.T) {
	k := load(t, map[string]string{
		"go.mod":                "module example.com/o/tools\n",
		"e/e.go":                "package e\nimport \"embed\"\n//go:embed web all:everything img/*.png \"with space.txt\"\nvar f embed.FS\n",
		"e/web/index.html":      "x",
		"e/web/deep/a.css":      "x",
		"e/web/.hidden":         "x",
		"e/web/_draft/b.css":    "x",
		"e/web/testdata/t.css":  "x",
		"e/web/other/go.mod":    "module other\n",
		"e/web/other/o.txt":     "x",
		"e/everything/.keep":    "x",
		"e/everything/_x/y":     "x",
		"e/img/a.png":           "x",
		"e/img/a.jpg":           "x",
		"e/with space.txt":      "x",
		"e/notembedded.txt":     "x",
		"e/web/template/tpl.go": "package tpl\nimport _ \"example.com/o/tools/missing\"\n",
	})
	_, files, _ := closure(t, k, "e")
	same(t, "files", files, "e/e.go", "e/everything/.keep", "e/everything/_x/y", "e/img/a.png", "e/web/deep/a.css",
		"e/web/index.html", "e/web/template/tpl.go", "e/web/testdata/t.css", "e/with space.txt")
}

func TestNativeSourceComesAlong(t *testing.T) {
	k := load(t, map[string]string{
		"go.mod":          "module example.com/o/tools\n",
		"n/n.go":          "package n\n\n// #cgo CFLAGS: -I${SRCDIR}/include\n// #include \"n.h\"\n// #include \"../shared/top.h\"\nimport \"C\"\n",
		"n/n.h":           "#include \"../shared/deep.h\"\n",
		"n/n.c":           "int x;\n",
		"n/add_amd64.s":   "#include \"textflag.h\"\n",
		"n/include/i.h":   "x",
		"n/notes.txt":     "x",
		"shared/top.h":    "x",
		"shared/deep.h":   "x",
		"shared/unused.h": "x",
	})
	_, files, _ := closure(t, k, "n")
	same(t, "files", files, "n/add_amd64.s", "n/include/i.h", "n/n.c", "n/n.go", "n/n.h", "shared/deep.h", "shared/top.h")
}

func TestNestedModulesAreOneTree(t *testing.T) {
	k := load(t, map[string]string{
		"go.mod":                 "module example.com/o/tools\nrequire example.net/lib v1.0.0\n",
		"top/t.go":               "package top\nimport _ \"example.com/o/tools/engine/graph\"\n",
		"engine/go.mod":          "module example.com/o/tools/engine\nrequire example.net/lib v1.5.0\nreplace example.net/lib => ./fork\n",
		"engine/e.go":            "package engine\n",
		"engine/graph/go.mod":    "module example.com/o/tools/engine/graph\nrequire example.net/lib v1.3.0\n",
		"engine/graph/g.go":      "package graph\nimport _ \"example.com/o/tools/engine\"\nimport _ \"example.net/lib\"\n",
		"engine/fork/go.mod":     "module example.net/lib\n",
		"engine/fork/lib.go":     "package lib\n",
		"engine/testdata/go.mod": "module example.com/o/tools/engine/testdata\n",
	})
	dirs, _, modules := closure(t, k, "top")
	same(t, "packages", dirs, "engine", "engine/graph", "top")
	same(t, "modules", modules, "example.net/lib")
	if dir, err := k.Find("example.com/o/tools/engine/graph"); err != nil || dir != "engine/graph" {
		t.Errorf("find by import path: %q, %v", dir, err)
	}
	if slices.Contains(k.Dirs(), "engine/fork") {
		t.Error("another project's module is offered as part of the kit")
	}
}

func TestListWeighsPackages(t *testing.T) {
	k := load(t, map[string]string{
		"go.mod":           "module example.com/o/tools\nrequire example.net/lib v1.0.0\n",
		"slipstock.json":   `{"never": ["licensed"], "public": ["small", "open*", "usesit", "licensed"]}`,
		"big/b.go":         "package big\nimport _ \"example.com/o/tools/small\"\nimport _ \"example.net/lib/x\"\n",
		"small/s.go":       "package small\n",
		"internal/i/i.go":  "package i\n",
		"cmd/tool/main.go": "package main\nfunc main() {}\n",
		"licensed/l.go":    "package licensed\n",
		"usesit/u.go":      "package usesit\nimport _ \"example.com/o/tools/licensed\"\n",
		"opener/s.go":      "package opener\nimport _ \"example.com/o/tools/secret/deep\"\n",
		"secret/deep/s.go": "package deep\n",
		"broken/b.go":      "package broken\nimport \"embed\"\n//go:embed gone\nvar f embed.FS\n",
	})
	weights, err := k.List()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]kit.Weight{}
	for _, w := range weights {
		got[w.Package] = w
	}
	same(t, "offered", slices.Sorted(maps.Keys(got)), "big", "broken", "opener", "secret/deep", "small", "usesit")
	if w := got["big"]; w.Packages != 2 || w.Lines != 4 || !slices.Equal(w.Modules, []string{"example.net/lib"}) {
		t.Errorf("big weighs %+v", w)
	}
	if got["opener"].Public || !got["small"].Public || got["secret/deep"].Public {
		t.Error("a package is only public when all it brings along is")
	}
	if got["usesit"].Problem == "" || got["broken"].Problem == "" {
		t.Error("packages that cannot be copied must say so")
	}
}

func TestTheMainBranchDecidesForOldRevisionsAndOtherBranches(t *testing.T) {
	repotest.Home(t)
	repo := repotest.Kit(t, map[string]string{"go.mod": "module example.com/o/tools\n", "a/a.go": "package a\n", "Font/f.go": "package font\n",
		"slipstock.json": `{"public": ["a", "Font"], "license": "project"}`})
	old := repotest.Git(t, repo, "rev-parse", "HEAD")
	repotest.Commit(t, repo, map[string]string{"slipstock.json": `{"public": ["Font"], "never": ["font/..."]}`})
	repotest.Git(t, repo, "checkout", "-q", "-b", "old", old)
	k, err := kit.NewRegistry(map[string]string{"tools": repo}, t.TempDir()).Load("tools", old)
	if err != nil {
		t.Fatal(err)
	}
	if k.Public("a/a.go") || k.SharesLicense() {
		t.Error("an old revision brings back what the owner has withdrawn")
	}
	if _, refused := k.Never("Font/f.go"); !refused || k.Public("Font/f.go") {
		t.Error("never must win, in any spelling")
	}
}

func TestMistakesInTheKitsSettingsAreErrors(t *testing.T) {
	for name, content := range map[string]string{
		"unknown field": `{"publik": ["x"]}`,
		"bad pattern":   `{"never": ["../x"]}`,
		"double star":   `{"public": ["data/**/x"]}`,
		"license":       `{"license": "mit"}`,
		"other name":    `{"name": "gadgets"}`,
	} {
		t.Run(name, func(t *testing.T) {
			repotest.Home(t)
			repo := repotest.Kit(t, map[string]string{"go.mod": "module example.com/o/tools\n", "slipstock.json": content})
			if _, err := kit.NewRegistry(map[string]string{"tools": repo}, t.TempDir()).Load("tools", ""); err == nil {
				t.Error("the mistake went unnoticed")
			}
		})
	}
}

func TestOnlyCommittedFilesAreRead(t *testing.T) {
	repotest.Home(t)
	repo := repotest.Kit(t, map[string]string{"go.mod": "module example.com/o/tools\n", "a/a.go": "package a\n"})
	repotest.Files(t, repo, map[string]string{"a/a.go": "package a // unfinished\n", "b/b.go": "package b\n"})
	r := kit.NewRegistry(map[string]string{"tools": repo}, t.TempDir())
	k, err := r.Load("tools", "")
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := k.Read("a/a.go"); string(data) != "package a\n" || k.Has("b/b.go") {
		t.Error("uncommitted work was read")
	}
	same(t, "uncommitted", r.Uncommitted("tools"), "a/a.go")
}

func TestAHookOfAnotherRepositoryDoesNotRedirectGit(t *testing.T) {
	repotest.Home(t)
	repo := repotest.Kit(t, map[string]string{"go.mod": "module example.com/o/tools\n"})
	other := repotest.Kit(t, map[string]string{"go.mod": "module example.com/o/other\n"})
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	k, err := kit.NewRegistry(map[string]string{"tools": repo}, t.TempDir()).Load("tools", "")
	if err != nil || k.Module != "example.com/o/tools" {
		t.Fatalf("read %v, %v", k, err)
	}
}

func TestARemoteKitIsClonedAndUpdated(t *testing.T) {
	repotest.Home(t)
	repo := repotest.Kit(t, map[string]string{"go.mod": "module example.com/o/tools\n", "a/a.go": "package a\n"})
	places, cache := map[string]string{"tools": "file://" + repo}, t.TempDir()
	first, err := kit.NewRegistry(places, cache).Load("tools", "")
	if err != nil {
		t.Fatal(err)
	}
	next := repotest.Commit(t, repo, map[string]string{"b/b.go": "package b\n"})
	second, err := kit.NewRegistry(places, cache).Load("tools", "")
	if err != nil || second.Revision != next || !second.Has("b/b.go") {
		t.Fatalf("the clone was not updated: %v", err)
	}
	// Without the network, a revision that is already here still works.
	if err := os.Rename(repo, repo+"-gone"); err != nil {
		t.Fatal(err)
	}
	if _, err := kit.NewRegistry(places, cache).Load("tools", first.Revision); err != nil {
		t.Errorf("a revision in the clone needs the network: %v", err)
	}
}

func TestRegisterAKit(t *testing.T) {
	home := repotest.Home(t)
	repo := repotest.Kit(t, map[string]string{"go.mod": "module example.com/o/tools\n", "sub/s.go": "package sub\n"})
	r, err := kit.UserRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Add("tools", filepath.Join(repo, "sub")); err == nil {
		t.Error("a folder inside a repository was accepted")
	}
	if _, err := r.Add("tools", repo); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "config", "slipstock", "kits.json")); err != nil {
		t.Error(err)
	}
	t.Setenv("SLIPSTOCK_KITS", "other="+repo)
	again, err := kit.UserRegistry()
	if err != nil {
		t.Fatal(err)
	}
	same(t, "names", again.Names(), "other", "tools")
	if _, err := again.Load("tolls", ""); err == nil || !strings.Contains(err.Error(), `"tools"`) {
		t.Errorf("no suggestion for a misspelled kit: %v", err)
	}
}

func TestAListedPackageSaysWhatElseHasToBeListed(t *testing.T) {
	repo := repotest.Kit(t, map[string]string{
		"go.mod":              "module example.com/owner/tools\n\ngo 1.26\n",
		"slipstock.json":      `{"public": ["table", "note"]}`,
		"table/table.go":      "package table\n\nimport _ \"example.com/owner/tools/internal/pad\"\n",
		"internal/pad/pad.go": "package pad\n",
		"note/note.go":        "package note\n",
		"shut/shut.go":        "package shut\n\nimport _ \"example.com/owner/tools/internal/pad\"\n",
	})
	k, err := kit.NewRegistry(map[string]string{"tools": repo}, t.TempDir()).Load("tools", "")
	if err != nil {
		t.Fatal(err)
	}
	weights, err := k.List()
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, w := range weights {
		got = append(got, fmt.Sprint(w.Package, " ", w.Public, " ", w.Unlisted))
	}
	if want := []string{"note true []", "shut false []", "table false [internal/pad]"}; !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
