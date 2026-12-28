package project

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/geoffmilleraz/slipstock/internal/repotest"
	"github.com/geoffmilleraz/slipstock/kit"
	"github.com/geoffmilleraz/slipstock/verify"
)

// with adds files to the small kit.
func with(files map[string]string) map[string]string {
	all := tools()
	maps.Copy(all, files)
	return all
}

func (w *world) tryGet(options GetOptions, packages ...string) error {
	w.t.Helper()
	_, err := w.open().Get("tools", "", packages, options)
	return err
}

func TestUnusualSourceFilesGoThereAndBack(t *testing.T) {
	const own = "example.com/owner/tools"
	files := map[string]string{
		"odd/crlf.go":  "//go:build !windows\r\n\r\npackage odd\r\n\r\nimport (\r\n\t\"fmt\"\r\n\t\"" + own + "/internal/paint\"\r\n)\r\n\r\nvar _ = fmt.Sprint(paint.Color)\r\n",
		"odd/bom.go":   "\xef\xbb\xbfpackage odd\n\nimport \"" + own + "/internal/paint\"\n\nvar B = paint.Color\n",
		"odd/messy.go": "package odd\nimport ( \"" + own + "/internal/paint\" ;  _ \"example.com/owner/tools/secret\"\n   \"fmt\" ) \nvar  M = fmt.Sprint( paint.Color)",
		"odd/text.go":  "//go:build ignore || !ignore\n// +build ignore !ignore\n\n/* import \"" + own + "/ui/card\" */\npackage odd // import \"" + own + "/odd\"\n\nimport `" + own + "/internal/paint` // see \"" + own + "/ui/card\"\n\n// import \"" + own + "/ui/card\"\nconst T = `\nimport \"" + own + "/ui/card\"\n//go:embed secret\n` + paint.Color\n",
	}
	w := newWorld(t, with(files), nil)
	w.get("", "odd")
	repotest.GoBuild(t, w.root)
	w.clean()
	if text := w.read("internal/tools/odd/text.go"); strings.Count(text, own) != strings.Count(files["odd/text.go"], own)-1 {
		t.Errorf("more than the import was changed:\n%s", text)
	}
	for name := range files {
		w.edit("internal/tools/"+name, func(s string) string { return s + "\n// An edit.\n" })
	}
	if _, err := w.open().BackApply("tools"); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if got := repotest.Read(t, w.repo, name); got != content+"\n// An edit.\n" {
			t.Errorf("%s came back as %q", name, got)
		}
	}
}

func TestACopyThatCannotTurnBackIsRefused(t *testing.T) {
	forward := func(name string) (string, bool) {
		if name == "example.com/owner/tools/internal/paint" {
			return "example.com/owner/app/internal/tools/internal/paint", true
		}
		return "", false
	}
	wrongBack := func(name string) (string, bool) {
		if name == "example.com/owner/app/internal/tools/internal/paint" {
			return "example.com/owner/tools/other", true
		}
		return "", false
	}
	source := []byte("package sample\n\nimport _ \"example.com/owner/tools/internal/paint\"\n")
	copy, err := render("tools", "sample/sample.go", source, style{header: true, sorted: true}, forward, wrongBack)
	if err == nil || copy != nil || !strings.Contains(err.Error(), "does not give the kit's file again") {
		t.Fatalf("copy %q, error %v", copy, err)
	}
}

func TestGitAttributesInACopyDoNotHideAnEdit(t *testing.T) {
	w := newWorld(t, with(map[string]string{"web/w.go": "package web\n\nimport \"embed\"\n\n//go:embed all:static\nvar F embed.FS\n", "web/static/.gitattributes": "* -diff binary eol=crlf\n", "web/static/a.txt": "one\ntwo\n"}), nil)
	w.get("", "web")
	w.edit("internal/tools/web/static/a.txt", edit("two", "three"))
	patch, err := w.open().BackApply("tools")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(patch.Text, "+three\n") || repotest.Read(t, w.repo, "web/static/a.txt") != "one\nthree\n" {
		t.Errorf("the edit does not show:\n%s", patch.Text)
	}
}

func TestPackagesThatDifferOnlyByCaseAreRefused(t *testing.T) {
	w := newWorld(t, tools(), nil)
	// The disk of this machine may not tell them apart, so the commit is written without a checkout.
	blob := repotest.Git(t, w.repo, "rev-parse", "HEAD:internal/paint/p.go")
	repotest.Git(t, w.repo, "update-index", "--add", "--cacheinfo", "100644,"+blob+",ui/Paint/a.go", "--cacheinfo", "100644,"+blob+",ui/paint/b.go")
	repotest.Git(t, w.repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "-m", "case")
	w.unchanged(func() error { return w.tryGet(GetOptions{}, "ui/Paint", "ui/paint") }, "ui/Paint", "ui/paint")
	w.get("", "ui/paint")
	w.clean()
	w.unchanged(func() error { return w.tryGet(GetOptions{}, "ui/Paint") }, "ui/Paint", "ui/paint")
}

func TestARenameThatOnlyChangesCase(t *testing.T) {
	w := newWorld(t, with(map[string]string{"data/x/Note.txt": "note\n", "data/x/n.go": "package x\n\nimport _ \"embed\"\n\n//go:embed *.txt\nvar S string\n"}), nil)
	w.get("", "data/x")
	repotest.Git(t, w.repo, "mv", "data/x/Note.txt", "data/x/note.txt")
	repotest.Commit(t, w.repo, nil)
	w.get("")
	w.clean()
}

func TestFileNamesThatNotEverySystemHasAreRefused(t *testing.T) {
	w := newWorld(t, tools(), nil)
	blob := repotest.Git(t, w.repo, "rev-parse", "HEAD:LICENSE.md")
	for _, name := range []string{"a\\..\\..\\b", "line\nAdd: x", "con.txt", "a:b", "bad\xff"} {
		repotest.Git(t, w.repo, "update-index", "--add", "--cacheinfo", "100644,"+blob+",secret/data/"+name)
		repotest.Files(t, w.repo, map[string]string{"secret/secret.go": "package secret\n\nimport \"embed\"\n\n//go:embed data/*\nvar F embed.FS\n"})
		repotest.Git(t, w.repo, "add", "secret/secret.go")
		repotest.Git(t, w.repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "-m", "name")
		w.unchanged(func() error { return w.tryGet(GetOptions{}, "secret") }, "file name")
		repotest.Git(t, w.repo, "reset", "-q", "--hard", "HEAD~1")
	}
}

func TestAPublicProjectDoesNotShowTheAddressOfAKitWithAnotherName(t *testing.T) {
	w := newWorld(t, map[string]string{"go.mod": "module github.com/acme/hidden\n", "slipstock.json": `{"public": ["a"]}`, "a/a.go": "package a // import \"github.com/acme/hidden/a\"\n"}, nil)
	w.unchanged(func() error { return w.tryGet(GetOptions{Public: true}, "a") }, "github.com/acme/hidden")
}

func TestTheOwnerOfARemoteKitCanCloseItAgain(t *testing.T) {
	w := newWorld(t, with(map[string]string{"slipstock.json": `{"public": ["secret", "internal/paint"]}`}), nil)
	first := repotest.Git(t, w.repo, "rev-parse", "HEAD")
	w.places["tools"] = "file://" + w.repo
	cache := t.TempDir()
	get := func(name string) error {
		p, err := Open(w.root, kit.NewRegistry(w.places, cache))
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.Get("tools", first, []string{name}, GetOptions{Public: true})
		return err
	}
	if err := get("internal/paint"); err != nil {
		t.Fatal(err)
	}
	repotest.Commit(t, w.repo, map[string]string{"slipstock.json": `{"public": ["internal/paint"]}`})
	w.unchanged(func() error { return get("secret") }, "does not offer secret")
}

func TestATestThatNeedsAnExportThatStaysBehind(t *testing.T) {
	w := newWorld(t, with(map[string]string{
		"internal/paint/export_test.go": "package paint\n\nimport _ \"" + toolsModule + "/secret\"\n\nvar Hook = 1\n",
		"internal/paint/out_test.go":    "package paint_test\n\nimport \"" + toolsModule + "/internal/paint\"\n\nvar _ = paint.Hook\n",
	}), nil)
	if err := w.tryGet(GetOptions{Tests: true}, "internal/paint"); err != nil {
		t.Fatal(err)
	}
	repotest.GoBuild(t, w.root)
}

func TestATestThatStaysSaysWhatWouldBringIt(t *testing.T) {
	files := tools()
	files["ui/card/more_test.go"] = "package card\n\nimport _ \"example.com/owner/tools/secret\"\n"
	files["slipstock.json"] = `{"public": ["ui", "internal/paint"]}`
	w := newWorld(t, files, nil)
	take := func(options GetOptions) (string, string) {
		t.Helper()
		options.DryRun = true
		r, err := w.open().Get("tools", "", []string{"ui/card"}, options)
		if err != nil || len(r.Left) != 1 {
			t.Fatalf("%+v, %v", r, err)
		}
		return r.Left[0].Take, r.Left[0].Why
	}
	if what, _ := take(GetOptions{Tests: true}); what != "tools secret" {
		t.Errorf("take %q", what)
	}
	if what, why := take(GetOptions{Tests: true, Public: true}); what != "" || !strings.Contains(why, "does not offer to public projects") {
		t.Errorf("take %q, why %q", what, why)
	}
}

func TestAMissingLicenseIsSaidWhenFilesArrive(t *testing.T) {
	files := tools()
	delete(files, "LICENSE.md")
	w := newWorld(t, files, nil)
	said := func(r *Result) bool {
		return slices.ContainsFunc(r.Notes, func(note string) bool { return strings.Contains(note, "no license file") })
	}
	if !said(w.get("", "ui/card")) {
		t.Error("not said when the copies arrived")
	}
	if said(w.get("", "ui/card")) {
		t.Error("said again although nothing changed")
	}
	if !said(w.get("", "ui/table")) {
		t.Error("not said when more arrived")
	}
}

func TestAllowDoesNotMakeAProjectPublic(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/card")
	w.unchanged(func() error { return w.tryGet(GetOptions{Allow: []string{"x"}}) }, "not public", "-public")
}

func TestAMisspelledKeyInTheLockIsAnError(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/card")
	w.edit(verify.LockName, edit(`"format"`, "\"publc\": true,\n  \"format\""))
	if _, err := verify.Check(w.root); err == nil || !strings.Contains(err.Error(), "publc") {
		t.Errorf("got %v", err)
	}
	w.edit(verify.LockName, func(s string) string { return strings.Replace(s, "\"publc\": true,\n", "", 1) + "}\n" })
	if _, err := verify.Check(w.root); err == nil {
		t.Error("the rest of a badly merged lock went unnoticed")
	}
}

func TestAFileOfTheFinderThatTheKitCommitted(t *testing.T) {
	w := newWorld(t, with(map[string]string{"web/w.go": "package web\n\nimport \"embed\"\n\n//go:embed all:s\nvar F embed.FS\n", "web/s/.DS_Store": "x"}), nil)
	w.get("", "web")
	w.clean()
}

func TestNothingHappensToALinkInTheKit(t *testing.T) {
	w := newWorld(t, with(map[string]string{"slipstock.json": `{"public": ["internal/paint"]}`, "secret/link.go": "link:../../outside.go", "secret/dir": "link:/etc"}), nil)
	if err := w.tryGet(GetOptions{Public: true}, "internal/paint"); err != nil {
		t.Errorf("a link in another package is in the way: %v", err)
	}
	w.unchanged(func() error { return w.tryGet(GetOptions{}, "secret") }, "link")
}

func TestAProgramThatIsKilledWhileItPutsThingsBack(t *testing.T) {
	w := newWorld(t, with(map[string]string{"data/x/Note.txt": "note\n", "data/x/n.go": "package x\n\nimport _ \"embed\"\n\n//go:embed *.txt\nvar S string\n"}), nil)
	w.get("", "data/x")
	before := repotest.Snapshot(t, w.root)
	repotest.Git(t, w.repo, "mv", "data/x/Note.txt", "data/x/note.txt")
	repotest.Commit(t, w.repo, map[string]string{"data/x/n.go": "package x\n\nimport _ \"embed\"\n\n//go:embed note.txt\nvar S string\n"})
	type stopped struct{}
	stop := func(at int, action func()) {
		n := 0
		afterStep = func(int) {
			if n++; n > at {
				panic(stopped{})
			}
		}
		defer func() {
			afterStep = func(int) {}
			if r := recover(); r != nil && r != (stopped{}) {
				panic(r)
			}
		}()
		action()
	}
	for _, done := range []int{1, 2, 4} {
		for undone := range 4 {
			p := w.open()
			stop(done, func() { _, _ = p.Get("tools", "", nil, GetOptions{}) })
			// A killed program does nothing more, so its journal is still there.
			if _, err := os.Stat(filepath.Join(w.root, journalName)); err != nil {
				t.Fatal("the journal is gone")
			}
			stop(undone, func() { _ = p.recover() })
			w.open()
			if after := repotest.Snapshot(t, w.root); !maps.Equal(before, after) {
				t.Fatalf("stopped after %d and then %d steps: %q", done, undone, slices.Sorted(maps.Keys(after)))
			}
		}
	}
}

func TestAFolderWithOtherFilesIsNotMixedWithCopies(t *testing.T) {
	w := newWorld(t, tools(), map[string]string{"internal/tools/mine/m.go": "package mine\n"})
	w.unchanged(func() error { return w.tryGet(GetOptions{}, "internal/paint") }, "slipstock adopt", "-dir")
}

func TestDiffShowsAnEditThatBreaksTheSyntax(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/card")
	w.edit("internal/tools/internal/paint/p.go", edit("package paint", "<<<<<<< package paint"))
	if patch, err := w.open().Diff(""); err != nil || !strings.Contains(patch.Text, "+<<<<<<< package paint") {
		t.Errorf("%v", err)
	}
}

func TestAFileThatIsOnlyAPointerToItsContentIsRefused(t *testing.T) {
	w := newWorld(t, with(map[string]string{"ui/card/card.css": "version https://git-lfs.github.com/spec/v1\noid sha256:00\nsize 5\n"}), nil)
	w.unchanged(func() error { return w.tryGet(GetOptions{}, "ui/card") }, "ui/card/card.css", "LFS")
}

func TestNeverAlsoCoversALicenseFile(t *testing.T) {
	w := newWorld(t, with(map[string]string{"LICENSE-2.txt": "The terms of one customer.\n", "slipstock.json": `{"never": ["LICENSE-2.txt"]}`}), nil)
	w.get("", "internal/paint")
	if _, err := os.Stat(filepath.Join(w.root, "internal/tools/LICENSE-2.txt")); err == nil {
		t.Error("the file was copied")
	}
	w.read("internal/tools/LICENSE.md")
}
