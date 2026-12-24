package kit_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/geoffmilleraz/slipstock/internal/repotest"
	"github.com/geoffmilleraz/slipstock/kit"
)

func TestOnlyLicensesCountAsLicenses(t *testing.T) {
	texts := []string{"LICENSE", "LICENSE.md", "LICENSE-APACHE-2.0", "LICENSE-2.0.txt", "LICENSE.MIT", "COPYING.LESSER", "licence.txt", "NOTICE", "LICENSE-BSD-3-Clause.txt"}
	files := map[string]string{"go.mod": "module example.com/k\n", "p/p.go": "package p\n"}
	for _, name := range append([]string{"license-keys-2024.json", "notice.v1.go", "license-check2.go", "COPYING-to-prod3.sh"}, texts...) {
		files["p/"+name] = "package p\n"
	}
	got := []string{}
	for _, name := range load(t, files).Licenses([]string{"p/p.go"}) {
		got = append(got, strings.TrimPrefix(name, "p/"))
	}
	slices.Sort(texts)
	same(t, "licenses", got, texts...)
}

func TestANestedGoModThatIsEmptyOnlyClosesItsFolder(t *testing.T) {
	k := load(t, map[string]string{"go.mod": "module example.com/k\n", "a/a.go": "package a\n\nimport _ \"example.com/k/b\"\n", "b/b.go": "package b\n", "web/go.mod": "// Keeps Go out of this folder.\n", "web/w.go": "package w\n"})
	same(t, "packages", k.Dirs(), "a", "b")
}

func TestAnotherModuleWithTheSamePathDoesNotTakeOver(t *testing.T) {
	k := load(t, map[string]string{"go.mod": "module example.com/k\n", "a/a.go": "package a\n\nimport _ \"example.com/k/b\"\n", "b/b.go": "package b\n", "template/go.mod": "module example.com/k\n", "template/b/b.go": "package b\n"})
	dirs, _, _ := closure(t, k, "a")
	same(t, "packages", dirs, "a", "b")
}

func TestABranchCannotOpenWhatTheRemoteMainBranchKeepsClosed(t *testing.T) {
	repotest.Home(t)
	origin := repotest.Kit(t, map[string]string{"go.mod": "module example.com/k\n", "a/a.go": "package a\n", "slipstock.json": `{"public": []}`})
	repotest.Git(t, origin, "checkout", "-q", "-b", "open")
	repotest.Commit(t, origin, map[string]string{"slipstock.json": `{"public": ["a"]}`})
	repotest.Git(t, origin, "checkout", "-q", "main")
	here := t.TempDir()
	repotest.Git(t, here, "clone", "-q", "-b", "open", origin, "k")
	k, err := kit.NewRegistry(map[string]string{"k": here + "/k"}, t.TempDir()).Load("k", "")
	if err != nil {
		t.Fatal(err)
	}
	if k.Public("a/a.go") {
		t.Error("the branch opened the package")
	}
}

func TestSettingsThatWouldBeIgnoredAreErrors(t *testing.T) {
	repotest.Home(t)
	for _, spec := range []string{`{"never": ["part:fonts"], "parts": {"fonts": ["f"]}}`, `{} {"never": ["a"]}`} {
		root := repotest.Kit(t, map[string]string{"go.mod": "module example.com/k\n", "f/f.woff": "x", "slipstock.json": spec})
		if _, err := kit.NewRegistry(map[string]string{"k": root}, t.TempDir()).Load("k", ""); err == nil || !strings.Contains(err.Error(), "slipstock.json") {
			t.Errorf("%s: got %v", spec, err)
		}
	}
}

func TestAPackageInTestDataIsNotCopiedAsCode(t *testing.T) {
	k := load(t, map[string]string{"go.mod": "module example.com/k\n", "a/a.go": "package a\n\nimport _ \"example.com/k/a/testdata/z\"\n", "a/testdata/z/z.go": "package z\n\nimport _ \"example.com/k/b\"\n", "b/b.go": "package b\n"})
	_, err := kit.Walk([]kit.Root{{Node: kit.Node{Kit: k.Name, Dir: "a"}}}, func(kit.Node, string, *kit.Step) (*kit.Kit, error) { return k, nil })
	if err == nil || !strings.Contains(err.Error(), "a/testdata/z") {
		t.Errorf("its imports would not be changed, and nobody is told: %v", err)
	}
}

func TestARemoteKitThatChangesItsMainBranch(t *testing.T) {
	repotest.Home(t)
	repo := repotest.Kit(t, map[string]string{"go.mod": "module example.com/k\n"})
	places, cache := map[string]string{"k": "file://" + repo}, t.TempDir()
	if _, err := kit.NewRegistry(places, cache).Load("k", ""); err != nil {
		t.Fatal(err)
	}
	repotest.Git(t, repo, "branch", "-m", "main", "trunk")
	next := repotest.Commit(t, repo, map[string]string{"a/a.go": "package a\n"})
	for range 2 {
		if k, err := kit.NewRegistry(places, cache).Load("k", ""); err != nil || k.Revision != next {
			t.Fatalf("still reads the old branch: %v", err)
		}
	}
}

func TestAPackageThatEmbedsItsGoModCannotBeCopied(t *testing.T) {
	k := load(t, map[string]string{"go.mod": "module example.com/k\n", "k.go": "package k\n\nimport \"embed\"\n\n//go:embed *\nvar F embed.FS\n"})
	if _, err := k.Package("."); err == nil || !strings.Contains(err.Error(), "go.mod") {
		t.Errorf("the copies would be cut off from the project: %v", err)
	}
}
