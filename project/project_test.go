package project

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/geoffmilleraz/slipstock/internal/repotest"
	"github.com/geoffmilleraz/slipstock/kit"
	"github.com/geoffmilleraz/slipstock/verify"
)

const toolsModule = "example.com/owner/tools"

// tools is a small kit. The package table needs card, and card needs an internal package and a stylesheet.
func tools() map[string]string {
	return map[string]string{
		"go.mod":     "module " + toolsModule + "\n\ngo 1.26\n\nrequire example.net/lib v1.2.0\n",
		"LICENSE.md": "The license of tools.\n",
		"ui/table/table.go": `// Package table draws tables.
package table

import (
	"fmt"

	"example.com/owner/tools/ui/card"
	"example.com/zebra"
)

// One is the first line.
var One = 1

// Two is the second line.
var Two = 2

// Draw draws.
func Draw() string { return fmt.Sprint(card.Draw(), zebra.Name) }
`,
		"ui/card/card.go":       "package card\n\nimport (\n\t_ \"embed\"\n\n\t\"example.com/owner/tools/internal/paint\"\n)\n\n//go:embed card.css\nvar css string\n\n// Draw draws.\nfunc Draw() string { return css + paint.Color }\n",
		"ui/card/card.css":      ".card {}\n",
		"ui/card/card_test.go":  "package card\n\nimport \"testing\"\n\nfunc TestDraw(t *testing.T) { Draw() }\n",
		"internal/paint/p.go":   "package paint\n\n// Color is a color.\nconst Color = \"red\"\n",
		"other/other.go":        "package other\n\nimport _ \"example.com/owner/tools/ui/card\"\n",
		"secret/secret.go":      "package secret\n",
		"usesecret/u.go":        "package usesecret\n\nimport _ \"example.com/owner/tools/usesecret/mid\"\n",
		"usesecret/mid/m.go":    "package mid\n\nimport _ \"example.com/owner/tools/secret\"\n",
		"licensed/font.woff":    "font",
		"licensed/user/user.go": "package user\n",
	}
}

type world struct {
	t        *testing.T
	repo     string // the kit
	root     string // the project
	registry *kit.Registry
	places   map[string]string
}

func newWorld(t *testing.T, kitFiles map[string]string, projectFiles map[string]string) *world {
	t.Helper()
	repotest.Home(t)
	w := &world{t: t, repo: repotest.Kit(t, kitFiles), root: repotest.Project(t, "example.com/owner/app", projectFiles)}
	w.places = map[string]string{"tools": w.repo}
	w.registry = kit.NewRegistry(w.places, t.TempDir())
	return w
}

func (w *world) open() *Project {
	w.t.Helper()
	p, err := Open(w.root, kit.NewRegistry(w.places, w.t.TempDir()))
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *world) get(revision string, packages ...string) *Result {
	w.t.Helper()
	r, err := w.open().Get("tools", revision, packages, GetOptions{})
	if err != nil {
		w.t.Fatal(err)
	}
	return r
}

func (w *world) verify() verify.Report {
	w.t.Helper()
	report, err := verify.Check(w.root)
	if err != nil {
		w.t.Fatal(err)
	}
	return report
}

func (w *world) clean() {
	w.t.Helper()
	if report := w.verify(); !report.OK() {
		w.t.Errorf("verify is not clean:\n%s", report)
	}
}

func (w *world) read(name string) string { w.t.Helper(); return repotest.Read(w.t, w.root, name) }

func (w *world) write(files map[string]string) { w.t.Helper(); repotest.Files(w.t, w.root, files) }

// unchanged runs something that must fail without touching the project.
func (w *world) unchanged(action func() error, words ...string) {
	w.t.Helper()
	before := repotest.Snapshot(w.t, w.root)
	err := action()
	if err == nil {
		w.t.Fatal("the command succeeded")
	}
	for _, word := range words {
		if !strings.Contains(err.Error(), word) {
			w.t.Errorf("the message does not name %q:\n%v", word, err)
		}
	}
	if after := repotest.Snapshot(w.t, w.root); !maps.Equal(before, after) {
		w.t.Errorf("the project changed: %v", slices.Sorted(maps.Keys(after)))
	}
}

func edit(from, to string) func(string) string {
	return func(s string) string { return strings.Replace(s, from, to, 1) }
}

func (w *world) edit(name string, change func(string) string) {
	w.t.Helper()
	before := w.read(name)
	after := change(before)
	if before == after {
		w.t.Fatalf("the edit of %s changes nothing", name)
	}
	w.write(map[string]string{name: after})
}

func TestGetCopiesAPackageAndWhatItNeeds(t *testing.T) {
	w := newWorld(t, tools(), nil)
	r := w.get("", "ui/table")
	want := []string{
		"go.mod", "slipstock.lock", "internal/tools/LICENSE.md", "internal/tools/internal/paint/p.go",
		"internal/tools/ui/card/card.css", "internal/tools/ui/card/card.go", "internal/tools/ui/table/table.go",
	}
	slices.Sort(want) // The names of slipstock's own files decide where they sort.
	if got := slices.Sorted(maps.Keys(repotest.Snapshot(t, w.root))); !slices.Equal(got, want) {
		t.Errorf("files:\n got %q\nwant %q", got, want)
	}
	table := w.read("internal/tools/ui/table/table.go")
	if !strings.HasPrefix(table, "// Copied from tools. Return a fix with: slipstock back tools\n\n// Package table draws tables.\npackage table\n") {
		t.Errorf("the copy starts with:\n%s", table[:200])
	}
	if !strings.Contains(table, "\"example.com/owner/app/internal/tools/ui/card\"\n") {
		t.Errorf("the import was not changed:\n%s", table)
	}
	if w.read("internal/tools/ui/card/card.css") != tools()["ui/card/card.css"] {
		t.Error("an embedded file changed")
	}
	if len(r.Modules) != 1 || r.Modules[0].Module != "example.com/zebra" {
		t.Errorf("modules to add: %+v", r.Modules)
	}
	if strings.Contains(w.read("slipstock.lock"), w.repo) || strings.Contains(w.read("slipstock.lock"), toolsModule) {
		t.Error("the lock says where the kit lives")
	}
	w.clean()

	if again := w.get("", "ui/table"); len(again.Added)+len(again.Changed)+len(again.Removed) != 0 {
		t.Errorf("the second get changed files: %+v", again)
	}
}

func TestCopiesBuildWithNativeCodeTestsAndEmbeds(t *testing.T) {
	w := newWorld(t, map[string]string{
		"go.mod":                "module " + toolsModule + "\n\ngo 1.26\n",
		"slipstock.json":        `{"trim": "pkg"}`,
		"LICENSE":               "x",
		"pkg/m/m.go":            "package m\n\n// int twice(int x);\nimport \"C\"\n\nimport \"example.com/owner/tools/pkg/m/sub\"\n\n// Twice doubles.\nfunc Twice(x int) int { return int(C.twice(C.int(x))) + sub.Zero }\n",
		"pkg/m/m.c":             "#include \"m.h\"\nint twice(int x) { return 2 * x; }\n",
		"pkg/m/m.h":             "int twice(int x);\n",
		"pkg/m/sub/s.go":        "package sub\n\nimport \"embed\"\n\n//go:embed all:data\nvar Data embed.FS\n\n// Zero is zero.\nconst Zero = 0\n",
		"pkg/m/sub/data/.x":     "x",
		"pkg/m/m_test.go":       "package m\n\nimport \"testing\"\n\nfunc TestTwice(t *testing.T) { helper(t) }\n",
		"pkg/m/help_test.go":    "package m\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc helper(t *testing.T) {\n\tif _, err := os.Stat(\"testdata/in.txt\"); err != nil || Twice(2) != 4 {\n\t\tt.Fatal(err)\n\t}\n}\n",
		"pkg/m/ext_test.go":     "package m_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/owner/tools/pkg/m\"\n)\n\nfunc TestOutside(t *testing.T) { m.Twice(1) }\n",
		"pkg/m/far_test.go":     "package m\n\nimport \"example.com/owner/tools/pkg/far\"\n\nvar farHelper = far.X\n",
		"pkg/m/uses_test.go":    "package m\n\nvar _ = farHelper\n",
		"pkg/m/testdata/in.txt": "x",
		"pkg/far/far.go":        "package far\n\n// X is X.\nconst X = 1\n",
	}, map[string]string{"main.go": "package main\n\nimport \"example.com/owner/app/internal/tools/m\"\n\nfunc main() { println(m.Twice(2)) }\n"})
	r, err := w.open().Get("tools", "", []string{"m"}, GetOptions{Tests: true})
	if err != nil {
		t.Fatal(err)
	}
	left := []string{}
	for _, l := range r.Left {
		left = append(left, l.File)
	}
	if want := []string{"tools pkg/m/far_test.go", "tools pkg/m/uses_test.go"}; !slices.Equal(left, want) {
		t.Errorf("tests left behind: %q, want %q", left, want)
	}
	w.clean()
	repotest.GoBuild(t, w.root)
	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = w.root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("the copied tests fail: %v\n%s", err, out)
	}
}

func TestUpdateChangesOnlyWhatTheKitChanged(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	before := repotest.Snapshot(t, w.root)
	repotest.Commit(t, w.repo, map[string]string{"internal/paint/p.go": "package paint\n\n// Color is a color.\nconst Color = \"blue\"\n"})
	r := w.get("")
	if want := []string{"internal/tools/internal/paint/p.go"}; !slices.Equal(r.Changed, want) || len(r.Added)+len(r.Removed) != 0 {
		t.Errorf("changed %q, added %q, removed %q", r.Changed, r.Added, r.Removed)
	}
	after := repotest.Snapshot(t, w.root)
	for name := range before {
		if name != "slipstock.lock" && name != r.Changed[0] && before[name] != after[name] {
			t.Errorf("%s changed", name)
		}
	}
	w.clean()
}

func TestAddingAPackageKeepsTheRevision(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/card")
	first := w.open().Lock.Kits["tools"].Revision
	repotest.Commit(t, w.repo, map[string]string{"internal/paint/p.go": "package paint\n\nconst Color = \"blue\"\n"})
	w.get("", "other")
	if got := w.open().Lock.Kits["tools"].Revision; got != first {
		t.Error("taking one more package also updated the kit")
	}
	w.clean()
}

func TestEditsOnBothSidesAreMerged(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	const table = "internal/tools/ui/table/table.go"
	w.edit(table, edit("var One = 1", "var One = 100"))
	repotest.Commit(t, w.repo, map[string]string{"ui/table/table.go": edit("Draw draws.", "Draw draws a table.")(tools()["ui/table/table.go"])})
	r := w.get("")
	if !slices.Equal(r.Merged, []string{table}) {
		t.Errorf("merged %q", r.Merged)
	}
	if got := w.read(table); !strings.Contains(got, "One = 100") || !strings.Contains(got, "draws a table") {
		t.Errorf("one side was lost:\n%s", got)
	}
	// The edit is still an edit.
	if report := w.verify(); len(report.Problems) != 1 || report.Problems[0].Kind != verify.Edited {
		t.Errorf("verify says:\n%s", report)
	}
}

func TestAConflictChangesNothingUntilItIsAskedFor(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	const table = "internal/tools/ui/table/table.go"
	w.edit(table, edit("var One = 1", "var One = 100"))
	repotest.Commit(t, w.repo, map[string]string{
		"ui/table/table.go":   edit("var One = 1", "var One = 7")(tools()["ui/table/table.go"]),
		"internal/paint/p.go": "package paint\n\nconst Color = \"blue\"\n",
	})
	w.unchanged(func() error {
		_, err := w.open().Get("tools", "", nil, GetOptions{})
		var found *Problem
		if err != nil && !errors.As(err, &found) {
			t.Errorf("a conflict is a finding, not a failure: %v", err)
		}
		return err
	}, table, "-merge")

	r, err := w.open().Get("tools", "", nil, GetOptions{Options: Options{Merge: true}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Conflicts, []string{table}) {
		t.Errorf("conflicts %q", r.Conflicts)
	}
	if got := w.read(table); !strings.Contains(got, "<<<<<<<") || !strings.Contains(got, "One = 100") || !strings.Contains(got, "One = 7") {
		t.Errorf("both sides must be there:\n%s", got)
	}
	// A second change of the same file has to wait until the marks are gone.
	repotest.Commit(t, w.repo, map[string]string{"ui/table/table.go": edit("var One = 1", "var One = 8")(tools()["ui/table/table.go"])})
	w.unchanged(func() error {
		_, err := w.open().Get("tools", "", nil, GetOptions{Options: Options{Merge: true}})
		return err
	}, "conflict marks")

	// Marks never reach the kit, not from a changed file and not from a new one.
	w.write(map[string]string{"internal/tools/ui/card/more.css": "<<<<<<< this project\n"})
	before := repotest.Snapshot(t, w.repo)
	for _, back := range []func(string) (*Patch, error){w.open().Back, w.open().BackApply} {
		if _, err := back("tools"); err == nil || !strings.Contains(err.Error(), table) || !strings.Contains(err.Error(), "more.css") {
			t.Errorf("marks must not reach the kit: %v", err)
		}
	}
	if !maps.Equal(before, repotest.Snapshot(t, w.repo)) {
		t.Error("the kit changed")
	}
}

func TestMarksThatStayAreSaidAgain(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	const table = "internal/tools/ui/table/table.go"
	w.edit(table, edit("var One = 1", "var One = 100"))
	repotest.Commit(t, w.repo, map[string]string{"ui/table/table.go": edit("var One = 1", "var One = 7")(tools()["ui/table/table.go"])})
	_, err := w.open().Get("tools", "", nil, GetOptions{})
	head := repotest.Git(t, w.repo, "rev-parse", "HEAD")
	if err == nil || !strings.Contains(err.Error(), "slipstock diff tools -update "+head[:12]) {
		t.Errorf("the way to see the kit's side: %v", err)
	}
	r, err := w.open().Get("tools", "", nil, GetOptions{Options: Options{Merge: true}})
	if err != nil || r.Marked != 1 {
		t.Fatalf("%+v, %v", r, err)
	}
	// The kit has nothing new now, and the file still cannot stay as it is.
	r = w.get("")
	if !slices.Equal(r.Conflicts, []string{table}) || len(r.Kept) != 0 || r.Marked != 0 {
		t.Errorf("conflicts %q, kept %q, marked %d", r.Conflicts, r.Kept, r.Marked)
	}
}

func TestDroppingAPackageThatIsStillNeededSaysWhy(t *testing.T) {
	w := newWorld(t, tools(), map[string]string{"main.go": "package main\n\nimport _ \"example.com/owner/app/internal/tools/other\"\n\nfunc main() {}\n"})
	w.get("", "ui/table", "other")
	for _, c := range []struct{ drop, want string }{
		{"other", "other stays, because main.go imports it"},
		{"other", "other stays, because main.go imports it"}, // saying it again is harmless
		{"internal/paint", "internal/paint stays, because ui/card needs it"},
	} {
		if r := w.get("", c.drop+"@none"); !slices.Contains(r.Notes, c.want) || len(r.Removed) != 0 {
			t.Errorf("%s: notes %q, removed %q", c.drop, r.Notes, r.Removed)
		}
	}
	w.unchanged(func() error {
		_, err := w.open().Get("tools", "", []string{"secret@none"}, GetOptions{})
		return err
	}, "secret was not asked for", "Asked for are: ui/table")
}

func TestAnEditThatCameBackFromTheKitIsNoLongerAnEdit(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	w.edit("internal/tools/ui/table/table.go", func(s string) string {
		s = strings.Replace(s, "var Two = 2", "var Two = 22", 1)
		return strings.Replace(s, "\t\"example.com/owner/app/internal/tools/ui/card\"\n", "\t\"example.com/owner/app/internal/tools/internal/paint\"\n\t\"example.com/owner/app/internal/tools/ui/card\"\n", 1) + "\nvar _ = paint.Color\n"
	})
	w.write(map[string]string{"internal/tools/ui/table/more.go": "package table\n\nimport \"example.com/owner/app/internal/tools/ui/card\"\n\nvar more = card.Draw()\n"})
	kinds := []string{}
	for _, p := range w.verify().Problems {
		kinds = append(kinds, p.Kind)
	}
	if !slices.Equal(kinds, []string{verify.Added, verify.Edited}) {
		t.Errorf("verify found %q", kinds)
	}

	patch, err := w.open().Back("tools")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(patch.Text, "owner/app") || strings.Contains(patch.Text, "Copied from") {
		t.Errorf("the patch shows the project:\n%s", patch.Text)
	}
	if patch, err = w.open().BackApply("tools"); err != nil || patch.Applied != w.repo {
		t.Fatalf("apply: %+v, %v", patch, err)
	}
	kitTable := repotest.Read(t, w.repo, "ui/table/table.go")
	if !strings.Contains(kitTable, "\t\"example.com/owner/tools/internal/paint\"\n\t\"example.com/owner/tools/ui/card\"\n\t\"example.com/zebra\"\n") {
		t.Errorf("the kit's imports are wrong:\n%s", kitTable)
	}
	if repotest.Read(t, w.repo, "ui/table/more.go") != "package table\n\nimport \"example.com/owner/tools/ui/card\"\n\nvar more = card.Draw()\n" {
		t.Error("the added file did not arrive")
	}
	repotest.Commit(t, w.repo, nil)
	w.get("")
	w.clean()
}

func TestRemovingTheFirstLineIsNoEdit(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/card")
	w.edit("internal/tools/ui/card/card.go", edit(header("tools"), ""))
	w.get("", "ui/card")
	w.clean()
}

func TestBackRefusesToTouchUnfinishedWorkInTheKit(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	w.edit("internal/tools/ui/table/table.go", edit("One = 1", "One = 5"))
	dirty := tools()["ui/table/table.go"] + "// unfinished\n"
	repotest.Files(t, w.repo, map[string]string{"ui/table/table.go": dirty})
	if _, err := w.open().BackApply("tools"); err == nil || !strings.Contains(err.Error(), "ui/table/table.go") {
		t.Errorf("got %v", err)
	}
	if repotest.Read(t, w.repo, "ui/table/table.go") != dirty {
		t.Error("the unfinished work was changed")
	}
}

func TestDiffShowsEditsAndUpdates(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	if patch, err := w.open().Diff(""); err != nil || !patch.Empty() {
		t.Fatalf("a fresh copy has a diff: %v\n%s", err, patch.Text)
	}
	w.edit("internal/tools/ui/card/card.css", edit("{}", "{ color: red }"))
	if err := os.Remove(filepath.Join(w.root, "internal/tools/internal/paint/p.go")); err != nil {
		t.Fatal(err)
	}
	patch, err := w.open().Diff("tools")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(patch.Text, "+.card { color: red }") || !strings.Contains(patch.Text, "deleted file") {
		t.Errorf("diff:\n%s", patch.Text)
	}
	// Undoing the patch gives the copies again.
	repotest.Git(t, w.root, "init", "-q")
	repotest.Files(t, w.root, map[string]string{"../fix.patch": patch.Text})
	repotest.Git(t, w.root, "apply", "-R", filepath.Join(filepath.Dir(w.root), "fix.patch"))
	w.clean()

	repotest.Commit(t, w.repo, map[string]string{"ui/card/card.css": ".card { }\n"})
	before := repotest.Snapshot(t, w.root)
	update, _, err := w.open().DiffUpdate("tools", "main")
	if err != nil || !strings.Contains(update.Text, "+.card { }") {
		t.Errorf("update diff: %v\n%s", err, update.Text)
	}
	if !maps.Equal(before, repotest.Snapshot(t, w.root)) {
		t.Error("diff changed the project")
	}
}

func TestARemovedPackageStopsAnUpdateOnlyWhileItIsImported(t *testing.T) {
	w := newWorld(t, tools(), map[string]string{"main.go": "package main\n\nimport _ \"example.com/owner/app/internal/tools/ui/card\"\n\nfunc main() {}\n"})
	w.get("", "ui/card")
	repotest.Commit(t, w.repo, map[string]string{
		"ui": "-", "other": "-",
		"ui/cards/card.go": "package cards\n",
	})
	w.unchanged(func() error {
		_, err := w.open().Get("tools", "", nil, GetOptions{})
		return err
	}, "main.go", "ui/card", `"ui/cards"`)
	w.write(map[string]string{"main.go": "package main\n\nimport _ \"example.com/owner/app/internal/tools/ui/cards\"\n\nfunc main() {}\n"})
	w.get("")
	if _, err := os.Stat(filepath.Join(w.root, "internal/tools/ui/card")); err == nil {
		t.Error("the old package is still there")
	}
	w.clean()
	repotest.GoBuild(t, w.root)
}

func TestTidyFollowsTheImports(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	w.write(map[string]string{"main.go": "package main\n\nimport _ \"example.com/owner/app/internal/tools/other\"\n\nfunc main() {}\n"})
	r, err := w.open().Tidy(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Added, "internal/tools/other/other.go") || !slices.Equal(r.Removed, []string{"internal/tools/ui/table/table.go"}) {
		t.Errorf("added %q, removed %q", r.Added, r.Removed)
	}
	if asked := w.open().Lock.Kits["tools"].Asked; !slices.Equal(asked, []string{"other"}) {
		t.Errorf("asked %q", asked)
	}
	w.clean()
	repotest.GoBuild(t, w.root)

	// Without any import, everything goes, and so does the kit in the lock.
	w.write(map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	if _, err := w.open().Tidy(Options{}); err != nil {
		t.Fatal(err)
	}
	left := []string{"go.mod", "slipstock.lock", "main.go"}
	slices.Sort(left)
	if got := slices.Sorted(maps.Keys(repotest.Snapshot(t, w.root))); !slices.Equal(got, left) {
		t.Errorf("left over: %q", got)
	}
}

func TestTidyNeverRemovesAnEdit(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	w.edit("internal/tools/ui/card/card.go", edit("Draw draws.", "Draw draws a card."))
	w.unchanged(func() error {
		_, err := w.open().Tidy(Options{Merge: true})
		return err
	}, "internal/tools/ui/card/card.go")
}

func TestAnEditThatNeedsAnotherPackageKeepsIt(t *testing.T) {
	w := newWorld(t, tools(), map[string]string{"main.go": "package main\n\nimport _ \"example.com/owner/app/internal/tools/internal/paint\"\n\nfunc main() {}\n"})
	w.get("", "internal/paint")
	w.write(map[string]string{"internal/tools/internal/paint/mine.go": "package paint\n\nimport _ \"example.com/owner/app/internal/tools/other\"\n"})
	if _, err := w.open().Tidy(Options{}); err != nil {
		t.Fatal(err)
	}
	w.read("internal/tools/other/other.go")
	if asked := w.open().Lock.Kits["tools"].Asked; !slices.Equal(asked, []string{"internal/paint"}) {
		t.Errorf("asked %q", asked)
	}
}

func TestFilesAddedByHandAreNeitherOverwrittenNorRemoved(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/card")
	w.write(map[string]string{"internal/tools/ui/card/extra.go": "package card\n\n// mine\n"})
	repotest.Commit(t, w.repo, map[string]string{"ui/card/extra.go": "package card\n\n// theirs\n"})
	w.unchanged(func() error {
		_, err := w.open().Get("tools", "", nil, GetOptions{})
		return err
	}, "internal/tools/ui/card/extra.go", "by hand")
	repotest.Commit(t, w.repo, map[string]string{"ui/card/extra.go": "-"})
	w.get("")
	if w.read("internal/tools/ui/card/extra.go") != "package card\n\n// mine\n" {
		t.Error("the added file changed")
	}
}

func TestAPublicProjectOnlyGetsWhatTheKitOffers(t *testing.T) {
	files := tools()
	files["theme/a.css"] = "a {}\n"
	files["slipstock.json"] = `{"never": ["licensed/..."], "parts": {"theme": ["theme"]}}`
	w := newWorld(t, files, nil)
	public := func(packages ...string) error {
		_, err := w.open().Get("tools", "", packages, GetOptions{Public: true})
		return err
	}
	// One refusal names the first chain and everything that is missing.
	w.unchanged(func() error { return public("usesecret") },
		"asked for\n  tools usesecret", `"usesecret", "usesecret/mid", "secret"`, "slipstock.json")
	w.unchanged(func() error { return public("theme") }, `"part:theme"`)
	w.unchanged(func() error {
		_, err := w.open().Get("tools", "", []string{"licensed/user"}, GetOptions{})
		return err
	}, "never")

	// The same package is fine in a private project, and then stops the project from becoming public.
	w.get("", "usesecret")
	w.unchanged(func() error {
		_, err := w.open().Get("", "", nil, GetOptions{Public: true})
		return err
	}, "secret")
	repotest.Commit(t, w.repo, map[string]string{"slipstock.json": `{"public": ["use*", "part:theme"], "parts": {"theme": ["theme"]}}`})
	w.unchanged(func() error { return public("theme") }, "tools usesecret/mid\n  tools secret", "commits that:\n  \"secret\"")
	repotest.Commit(t, w.repo, map[string]string{"slipstock.json": `{"public": ["use*", "part:theme", "secret"], "parts": {"theme": ["theme"]}}`})
	if err := public("theme@HEAD"); err == nil {
		t.Error("a part has no revision of its own")
	}
	w.get("HEAD", "theme")
	if err := public(); err != nil {
		t.Fatal(err)
	}
	w.clean()
}

func TestAPublicProjectSaysHowMuchItShows(t *testing.T) {
	files := tools()
	files["slipstock.json"] = `{"public": ["ui", "internal/paint", "other"]}`
	w := newWorld(t, files, nil)
	r, err := w.open().Get("tools", "", []string{"ui/card"}, GetOptions{Public: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"internal/paint", "ui/card"}
	if s := r.Shown[0]; !slices.Equal(s.Packages, want) || !slices.Equal(s.New, want) || s.OfPackages != 8 || s.Lines != 17 || s.OfLines <= s.Lines {
		t.Errorf("shown: %+v", s)
	}
	if r = w.get("", "other"); !slices.Equal(r.Shown[0].New, []string{"other"}) || len(r.Shown[0].Packages) != 3 {
		t.Errorf("shown after one more: %+v", r.Shown[0])
	}
	if r, err = w.open().Tidy(Options{}); err != nil || !slices.Contains(r.Notes, historyNote) {
		t.Errorf("removing copies does not remove them from the history: %+v, %v", r, err)
	}
}

func TestAdoptTellsAPublicProjectWhatIsClosed(t *testing.T) {
	w := newWorld(t, tools(), map[string]string{"copy/ui/card/card.css": ".card {}\n", "slipstock.lock": `{"format": 1, "kits": {}, "public": true}`})
	a, err := w.open().Adopt("tools", AdoptOptions{Dir: "copy", Revision: "HEAD"})
	if err != nil || !slices.Equal(a.Closed, []string{"ui/card"}) || !slices.Contains(a.Notes, historyNote) {
		t.Errorf("%+v, %v", a, err)
	}
}

func TestEmbeddingSomethingLicensedIsRefused(t *testing.T) {
	files := tools()
	files["slipstock.json"] = `{"never": ["*/*/*.woff"]}`
	files["font/font.go"] = "package font\n\nimport \"embed\"\n\n//go:embed files\nvar f embed.FS\n"
	files["font/files/x.woff"] = "x"
	w := newWorld(t, files, nil)
	w.unchanged(func() error {
		_, err := w.open().Get("tools", "", []string{"font"}, GetOptions{})
		return err
	}, "font/files/x.woff", "tools font")
}

func TestPublicProjectDoesNotShowPrivateText(t *testing.T) {
	// The texts are put together here, so this file passes the repository's own privacy check.
	address, repository, home := "someone"+"@company.org", "github.com/owner/tools", "/"+"Users/ada"
	files := tools()
	files["ui/card/note.go"] = "package card\n\n// Ask " + address + ", see " + repository + " and " + home + "/code.\n"
	files["slipstock.json"] = `{"public": ["*"]}`
	w := newWorld(t, files, nil)
	w.unchanged(func() error {
		_, err := w.open().Get("tools", "", []string{"ui/card"}, GetOptions{Public: true})
		return err
	}, "internal/tools/ui/card/note.go", address, repository, home)
	allow := []string{address, repository, home}
	if _, err := w.open().Get("tools", "", []string{"ui/card"}, GetOptions{Public: true, Allow: allow}); err != nil {
		t.Fatal(err)
	}
	w.clean()
}

func TestVerifyNeedsNoKit(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	if err := os.RemoveAll(w.repo); err != nil {
		t.Fatal(err)
	}
	w.clean()
	w.edit("internal/tools/ui/card/card.go", edit("draws", "paints"))
	if w.verify().OK() {
		t.Error("an edit went unnoticed")
	}
	w.unchanged(func() error {
		_, err := w.open().Tidy(Options{})
		return err
	}, "slipstock kit tools")
}

func TestLinksAndNestedModulesInTheTargetAreRefused(t *testing.T) {
	outside := t.TempDir()
	for name, files := range map[string]map[string]string{
		"linked folder":  {"internal": "link:" + outside},
		"linked package": {"internal/tools/ui/card": "link:" + outside},
		"linked file":    {"internal/tools/ui/card/card.go": "link:" + filepath.Join(outside, "x.go")},
		"module above":   {"internal/go.mod": "module other\n"},
		"module inside":  {"internal/tools/ui/go.mod": "module other\n"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, tools(), files)
			w.unchanged(func() error {
				_, err := w.open().Get("tools", "", []string{"ui/table"}, GetOptions{})
				return err
			})
			if entries, _ := os.ReadDir(outside); len(entries) != 0 {
				t.Error("something was written outside the project")
			}
		})
	}
	w := newWorld(t, tools(), nil)
	for _, dir := range []string{"../out", "/tmp/out", ".", "a/../../b", "testdata/x", ".hidden"} {
		w.unchanged(func() error {
			_, err := w.open().Get("tools", "", []string{"ui/table"}, GetOptions{Dir: dir})
			return err
		})
	}
}

func TestALockCannotPointOutsideTheProject(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/card")
	good := w.read("slipstock.lock")
	for _, bad := range []string{
		strings.Replace(good, `"internal/tools"`, `"../elsewhere"`, 1),
		strings.Replace(good, `"ui/card/card.css"`, `"../../../card.css"`, 1),
		"<<<<<<< ours\n" + good,
	} {
		w.write(map[string]string{"slipstock.lock": bad})
		if _, err := verify.Check(w.root); err == nil {
			t.Error("verify accepted a bad lock")
		}
		if _, err := Open(w.root, w.registry); err == nil {
			t.Error("a bad lock was opened")
		}
	}
}

func TestAKitThatCarriesCopiesOfAnotherKit(t *testing.T) {
	repotest.Home(t)
	base := repotest.Kit(t, map[string]string{
		"go.mod": "module example.com/owner/base\n\ngo 1.26\n", "slipstock.json": `{"trim": "pkg/"}`, "LICENSE": "base\n",
		"pkg/kind/kind.go": "package kind\n\n// Kind is shared by everyone.\ntype Kind string\n",
		"pkg/late/late.go": "package late\n",
	})
	baseOld := repotest.Git(t, base, "rev-parse", "HEAD")
	baseNew := repotest.Commit(t, base, map[string]string{"pkg/kind/new.go": "package kind\n"})

	// The kit "carrier" carries base through slipstock, and the kit "nested" carries it as a module with a stamp.
	carrier := repotest.Kit(t, map[string]string{"go.mod": "module example.com/owner/carrier\n\ngo 1.26\n", "LICENSE": "x"})
	places := map[string]string{"base": base, "carrier": carrier}
	p, err := Open(carrier, kit.NewRegistry(places, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Get("base", baseOld, []string{"kind"}, GetOptions{Dir: "third/base"}); err != nil {
		t.Fatal(err)
	}
	repotest.Commit(t, carrier, map[string]string{"g/g.go": "package g\n\nimport \"example.com/owner/carrier/third/base/kind\"\n\n// Make makes one.\nfunc Make() kind.Kind { return \"g\" }\n"})
	nested := repotest.Kit(t, map[string]string{
		"go.mod":                            "module example.com/owner/nested\n\ngo 1.26\n\nrequire example.com/owner/base v0.0.0\n\nreplace example.com/owner/base => ./third_party/base\n",
		"LICENSE":                           "x",
		"n/n.go":                            "package n\n\nimport \"example.com/owner/base/pkg/kind\"\n\n// Take takes one.\nfunc Take(kind.Kind) {}\n",
		"third_party/base/go.mod":           "module example.com/owner/base\n",
		"third_party/base/pkg/kind/kind.go": "package kind\n\ntype Kind string\n",
		"third_party/base/.vendor-commit":   baseOld + "\n",
	})

	root := repotest.Project(t, "example.com/owner/app", map[string]string{
		"main.go": "package main\n\nimport (\n\t\"example.com/owner/app/internal/carrier/g\"\n\t\"example.com/owner/app/internal/nested/n\"\n)\n\nfunc main() { n.Take(g.Make()) }\n",
	})
	get := func(name, revision string, packages ...string) error {
		p, err := Open(root, kit.NewRegistry(places, t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.Get(name, revision, packages, GetOptions{})
		return err
	}
	if err := get("carrier", "", "g"); err != nil {
		t.Fatal(err)
	}
	places["nested"] = nested
	if err := get("nested", "", "n"); err != nil {
		t.Fatal(err)
	}
	lock, err := verify.ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if lock.Kits["base"].Revision != baseOld {
		t.Errorf("without a revision of its own, the project should get the one the kit used, not %s", lock.Kits["base"].Version)
	}
	// It compiles only when both kits use the same type.
	repotest.GoBuild(t, root)

	if err := get("base", baseNew); err != nil {
		t.Fatal(err)
	}
	if err := get("carrier", ""); err != nil {
		t.Fatal(err)
	}
	if lock, _ = verify.ReadLock(root); lock.Kits["base"].Revision != baseNew {
		t.Error("another kit moved base away from the project's own revision")
	}
	repotest.GoBuild(t, root)

	// Edits of a file that uses both kits go back in the kit's own terms.
	repotest.Files(t, root, map[string]string{"internal/carrier/g/g.go": strings.Replace(repotest.Read(t, root, "internal/carrier/g/g.go"), "makes one", "makes a kind", 1)})
	p, err = Open(root, kit.NewRegistry(places, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if patch, err := p.BackApply("carrier"); err != nil || strings.Count(patch.Text, "\n+") != 2 {
		t.Errorf("back: %v\n%s", err, patch.Text)
	}

	delete(places, "base")
	other := repotest.Project(t, "example.com/owner/other", nil)
	if p, err = Open(other, kit.NewRegistry(places, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Get("nested", "", []string{"n"}, GetOptions{}); err == nil || !strings.Contains(err.Error(), "slipstock kit base") {
		t.Errorf("a carried kit that is not known must be named: %v", err)
	}
}

func TestAnInterruptedChangeIsUndone(t *testing.T) {
	if os.Getenv("SLIPSTOCK_TEST_ROOT") != "" {
		return
	}
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	w.edit("internal/tools/ui/card/card.css", edit("{}", "{ }"))
	before := repotest.Snapshot(t, w.root)
	repotest.Commit(t, w.repo, map[string]string{
		"ui/table/table.go": edit("One = 1", "One = 3")(tools()["ui/table/table.go"]), "ui/table/new.go": "package table\n",
		"internal/paint/p.go": "-", "internal/paint/q.go": "package paint\n\n// Color is a color.\nconst Color = \"red\"\n",
	})
	for _, stop := range []string{"0", "1", "2", "3", "4"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperDiesInTheMiddle$")
		cmd.Env = append(os.Environ(), "SLIPSTOCK_TEST_ROOT="+w.root, "SLIPSTOCK_TEST_KIT="+w.repo, "SLIPSTOCK_TEST_STOP="+stop)
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "stopping") {
			t.Fatalf("the helper did not stop: %v\n%s", err, out)
		}
		if report := w.verify(); report.OK() || report.Problems[0].Kind != verify.Interrupted {
			t.Errorf("verify does not notice the interruption:\n%s", report)
		}
		w.open()
		if after := repotest.Snapshot(t, w.root); !maps.Equal(before, after) {
			t.Fatalf("after step %s the project is not as it was: %q", stop, slices.Sorted(maps.Keys(after)))
		}
	}
	w.get("")
	if !strings.Contains(w.read("internal/tools/ui/table/table.go"), "One = 3") || w.read("internal/tools/ui/card/card.css") != ".card { }\n" {
		t.Error("the update after the interruption is wrong")
	}
}

func TestHelperDiesInTheMiddle(t *testing.T) {
	root := os.Getenv("SLIPSTOCK_TEST_ROOT")
	if root == "" {
		t.Skip("another test runs this one")
	}
	afterStep = func(done int) {
		if os.Getenv("SLIPSTOCK_TEST_STOP") == string(rune('0'+done)) {
			println("stopping")
			os.Exit(3)
		}
	}
	p, err := Open(root, kit.NewRegistry(map[string]string{"tools": os.Getenv("SLIPSTOCK_TEST_KIT")}, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Get("tools", "", nil, GetOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestAFailureInTheMiddleIsUndone(t *testing.T) {
	w := newWorld(t, tools(), nil)
	w.get("", "ui/table")
	repotest.Commit(t, w.repo, map[string]string{"ui/table/table.go": edit("One = 1", "One = 3")(tools()["ui/table/table.go"]), "internal/paint/p.go": "package paint\n\nconst Color = \"blue\"\n"})
	before := repotest.Snapshot(t, w.root)
	afterStep = func(done int) {
		if done == 1 { // Somebody saves a file that is about to be replaced.
			w.write(map[string]string{"internal/tools/ui/table/table.go": "package table // typed just now\n"})
		}
	}
	t.Cleanup(func() { afterStep = func(int) {} })
	if _, err := w.open().Get("tools", "", nil, GetOptions{}); err == nil || !strings.Contains(err.Error(), "table.go") {
		t.Fatalf("got %v", err)
	}
	before["internal/tools/ui/table/table.go"] = "package table // typed just now\n"
	if after := repotest.Snapshot(t, w.root); !maps.Equal(before, after) {
		t.Error("the project is not as it was, with the file that was just saved")
	}
}

func TestTwoCommandsAtOnceBothSucceed(t *testing.T) {
	w := newWorld(t, tools(), nil)
	var wait sync.WaitGroup
	errs := make([]error, 4)
	for i, name := range []string{"ui/table", "other", "secret", "usesecret"} {
		p := w.open()
		wait.Go(func() { _, errs[i] = p.Get("tools", "", []string{name}, GetOptions{}) })
	}
	wait.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if asked := w.open().Lock.Kits["tools"].Asked; !slices.Equal(asked, []string{"other", "secret", "ui/table", "usesecret"}) {
		t.Errorf("asked %q", asked)
	}
	w.clean()
}

func TestADryRunReportsAndWritesNothing(t *testing.T) {
	w := newWorld(t, tools(), nil)
	before := repotest.Snapshot(t, w.root)
	r, err := w.open().Get("tools", "", []string{"ui/table"}, GetOptions{Options: Options{DryRun: true}})
	if err != nil || len(r.Added) != 5 {
		t.Fatalf("%+v, %v", r, err)
	}
	if !maps.Equal(before, repotest.Snapshot(t, w.root)) {
		t.Error("a dry run changed the project")
	}
}

func TestAdoptCopiesMadeByHand(t *testing.T) {
	replace := func(s string) string { return strings.ReplaceAll(s, toolsModule, "example.com/owner/app/third/tools") }
	copies := map[string]string{"main.go": "package main\n\nimport _ \"example.com/owner/app/third/tools/ui/table\"\n\nfunc main() {}\n"}
	for _, name := range []string{"ui/table/table.go", "ui/card/card.go", "ui/card/card.css", "ui/card/card_test.go", "internal/paint/p.go", "other/other.go"} {
		copies["third/tools/"+name] = replace(tools()[name])
	}
	copies["third/tools/ui/table/table.go"] = strings.Replace(copies["third/tools/ui/table/table.go"], "One = 1\n", "One = 9\n\n", 1)
	copies["third/tools/ui/table/local.go"] = "package table\n\nimport _ \"example.com/owner/app/third/tools/ui/card\"\n"
	copies["third/tools/README.local"] = "x"
	// Whoever made these copies left the import in the CUE file alone.
	kitFiles := tools()
	kitFiles["ui/table/schema.cue"] = "package table\n\nimport \"example.com/owner/tools/ui/card\"\n\nx: card.#Y\n"
	copies["third/tools/ui/table/schema.cue"] = kitFiles["ui/table/schema.cue"]
	w := newWorld(t, kitFiles, copies)
	revision := repotest.Git(t, w.repo, "rev-parse", "HEAD")
	repotest.Commit(t, w.repo, map[string]string{"ui/table/table.go": edit("Draw draws.", "Draw draws a table.")(tools()["ui/table/table.go"])})
	before := repotest.Snapshot(t, w.root)
	a, err := w.open().Adopt("tools", AdoptOptions{Dir: "third/tools", Revision: revision[:10]})
	if err != nil {
		t.Fatal(err)
	}
	if a.Files != 7 || a.Same != 6 || !slices.Equal(a.Loose, []string{"third/tools/ui/table/schema.cue"}) || len(a.Edited) != 1 || a.Edited[0] != (Edit{"third/tools/ui/table/table.go", 2, 1}) {
		t.Errorf("%+v", a)
	}
	if !slices.Equal(a.Added, []string{"third/tools/README.local", "third/tools/ui/table/local.go"}) ||
		!slices.Equal(a.Missing, []string{"third/tools/LICENSE.md"}) || !slices.Equal(a.Unused, []string{"third/tools/other"}) || !a.Tests {
		t.Errorf("%+v", a)
	}
	after := repotest.Snapshot(t, w.root)
	delete(after, "slipstock.lock")
	if !maps.Equal(before, after) {
		t.Error("adopt changed a copy")
	}
	patch, err := w.open().Back("tools")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(patch.Edited, []string{"third/tools/ui/table/table.go"}) || strings.Contains(patch.Text, "owner/app") {
		t.Errorf("back:\n%s", patch.Text)
	}
	if r, err := w.open().Tidy(Options{DryRun: true}); err != nil || len(r.Changed) != 0 || !slices.Equal(r.Removed, []string{"third/tools/other/other.go"}) {
		t.Errorf("tidy after adopt: %+v, %v", r, err)
	}
	// The extra blank line in the edit must not make slipstock think that the copy once had its first line.
	if before, _ := w.open().Diff("tools"); strings.Contains(before.Text, "Copied from") {
		t.Errorf("diff:\n%s", before.Text)
	}
	// An update keeps the form that the copies had, merges the edit and changes nothing else.
	r := w.get("")
	if !slices.Equal(r.Merged, []string{"third/tools/ui/table/table.go"}) || len(r.Changed) != 0 || strings.Contains(w.read("third/tools/ui/table/table.go"), "Copied from") {
		t.Errorf("update: %+v", r)
	}
}

func TestOutsideModulesAreNamedWithTheNewestVersion(t *testing.T) {
	files := tools()
	files["go.mod"] = "module " + toolsModule + "\n\ngo 1.26.1\n\nrequire (\n\texample.com/zebra v1.4.0\n\texample.net/lib v1.2.0\n)\n"
	w := newWorld(t, files, nil)
	w.write(map[string]string{"go.mod": "module example.com/owner/app\n\ngo 1.25\n\nrequire example.com/zebra v1.3.0\n"})
	r := w.get("", "ui/table")
	got := []string{}
	for _, m := range r.Modules {
		got = append(got, m.Module+"@"+m.Version)
	}
	if !slices.Equal(got, []string{"example.com/zebra@v1.4.0", "go@1.26.1"}) {
		t.Errorf("modules %q", got)
	}
}

func TestPartsAreCopiedWithTheirImports(t *testing.T) {
	files := tools()
	files["slipstock.json"] = `{"parts": {"rules": ["pack/..."]}}`
	files["pack/rules.cue"] = "// Rules.\npackage rules\n\nimport (\n\t\"strings\"\n\ts \"example.com/owner/tools/pack/schema@v0:schema\"\n)\n\nx: s.#X & \"example.com/owner/tools/pack\"\n"
	files["pack/schema/s.cue"] = "package schema\n\n#X: string\n"
	w := newWorld(t, files, nil)
	w.get("", "rules")
	want := strings.Replace(files["pack/rules.cue"], "s \"example.com/owner/tools/pack", "s \"example.com/owner/app/internal/tools/pack", 1)
	if got := w.read("internal/tools/pack/rules.cue"); got != want {
		t.Errorf("got\n%s", got)
	}
	if _, err := w.open().Tidy(Options{}); err != nil {
		t.Fatal(err)
	}
	w.read("internal/tools/pack/rules.cue")
	w.clean()
}

func TestAFileCanBeAskedForAndDropped(t *testing.T) {
	files := tools()
	files["docs/guide.md"] = "guide\n"
	w := newWorld(t, files, nil)
	w.get("", "ui/card", "docs/guide.md")
	w.unchanged(func() error {
		_, err := w.open().Get("tools", "", []string{"ui/card/card.go"}, GetOptions{})
		return err
	}, "whole")
	w.read("internal/tools/docs/guide.md")
	w.clean()
	w.get("", "docs/guide.md@none")
	if r := w.verify(); r.Files != 4 {
		t.Errorf("%d files are left", r.Files)
	}
	w.get("", "ui/card@none", "other")
	if asked := w.open().Lock.Kits["tools"].Asked; !slices.Equal(asked, []string{"other"}) {
		t.Errorf("asked %q", asked)
	}
}

func TestHelpersOfCopiedTestsSurviveTidy(t *testing.T) {
	files := tools()
	files["ui/card/card_test.go"] = "package card\n\nimport (\n\t\"testing\"\n\n\t\"example.com/owner/tools/testhelp\"\n)\n\nfunc TestDraw(t *testing.T) { testhelp.Check(t) }\n"
	files["testhelp/t.go"] = "package testhelp\n\nimport \"testing\"\n\n// Check checks.\nfunc Check(t *testing.T) {}\n"
	w := newWorld(t, files, map[string]string{"main.go": "package main\n\nimport _ \"example.com/owner/app/internal/tools/ui/card\"\n\nfunc main() {}\n"})
	if _, err := w.open().Get("tools", "", []string{"ui/card", "testhelp"}, GetOptions{Tests: true}); err != nil {
		t.Fatal(err)
	}
	if r, err := w.open().Tidy(Options{}); err != nil || len(r.Removed) != 0 {
		t.Errorf("removed %q, %v", r.Removed, err)
	}
	repotest.GoTest(t, w.root)
}

func TestWhyShowsTheShortestChain(t *testing.T) {
	w := newWorld(t, tools(), map[string]string{"cmd/x/main.go": "package main\n\nimport _ \"example.com/owner/app/internal/tools/ui/table\"\n\nfunc main() {}\n"})
	w.get("", "ui/table", "other")
	if err := os.RemoveAll(w.repo); err != nil {
		t.Fatal(err)
	}
	links, err := w.open().Why("internal/paint")
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, l := range links {
		got = append(got, strings.TrimPrefix(l.Package, "example.com/owner/app/"))
	}
	if want := []string{"cmd/x", "internal/tools/ui/table", "internal/tools/ui/card", "internal/tools/internal/paint"}; !slices.Equal(got, want) {
		t.Errorf("chain %q", got)
	}
	if links, err = w.open().Why("example.com/zebra"); err != nil || len(links) != 3 {
		t.Errorf("an outside module: %v, %v", links, err)
	}
	var found *Problem
	if _, err := w.open().Why("other"); !errors.As(err, &found) {
		t.Errorf("a package that nothing imports: %v", err)
	}
}

func TestTheKitsOwnerCanGiveTheProjectsLicense(t *testing.T) {
	files := tools()
	files["slipstock.json"] = `{"license": "project"}`
	w := newWorld(t, files, nil)
	const file = "internal/tools/LICENSE.md"
	w.get("", "ui/card")
	if w.read(file) != "The license of tools.\n" {
		t.Error("a project without a license needs the kit's")
	}
	w.write(map[string]string{"LICENSE": "The license of app.\n"})
	w.get("")
	if text := w.read(file); strings.Contains(text, "The license of tools") || !strings.Contains(text, "this project's license") {
		t.Errorf("notice: %q", text)
	}
	w.clean()
	repotest.Commit(t, w.repo, map[string]string{"slipstock.json": "{}"})
	w.get("")
	if w.read(file) != "The license of tools.\n" {
		t.Error("the owner took the permission back, and the kit's license did not return")
	}
	w.clean()
}

func TestTheNearestLicenseCanCountAlone(t *testing.T) {
	files := tools()
	files["secret/LICENSE"] = "The license of secret.\n"
	w := newWorld(t, files, nil)
	licenses := func() string {
		var found []string
		for _, name := range []string{"LICENSE.md", "secret/LICENSE"} {
			if _, err := os.Stat(filepath.Join(w.root, "internal/tools", name)); err == nil {
				found = append(found, name)
			}
		}
		return strings.Join(found, " and ")
	}
	w.get("", "secret")
	if got := licenses(); got != "LICENSE.md and secret/LICENSE" {
		t.Errorf("unless the owner says otherwise both come along, not %q", got)
	}
	repotest.Commit(t, w.repo, map[string]string{"slipstock.json": `{"license": "nearest"}`})
	if notes := w.get("").Notes; slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, "no license file") }) {
		t.Errorf("the copy has a license: %q", notes)
	}
	if got := licenses(); got != "secret/LICENSE" {
		t.Errorf("a folder with a license of its own needs only that one, not %q", got)
	}
	w.get("", "ui/card")
	if got := licenses(); got != "LICENSE.md and secret/LICENSE" {
		t.Errorf("a folder without one needs the kit's: %q", got)
	}
	w.clean()
}
