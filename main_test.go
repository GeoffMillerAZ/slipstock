package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/geoffmilleraz/slipstock/internal/repotest"
	"github.com/geoffmilleraz/slipstock/project"
	"github.com/geoffmilleraz/slipstock/verify"
)

func cli(t *testing.T, code int, args ...string) (stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	if got := run(args, &out, &errs); got != code {
		t.Fatalf("slipstock %s: exit code %d, want %d\n%s%s", strings.Join(args, " "), got, code, &out, &errs)
	}
	return out.String(), errs.String()
}

func TestTheWholeLoop(t *testing.T) {
	repotest.Home(t)
	repo := repotest.Kit(t, map[string]string{
		"go.mod":             "module example.com/owner/tools\n\ngo 1.26\n",
		"LICENSE":            "x\n",
		"slipstock.json":     `{"parts": {"theme": ["css"]}}`,
		"greet/greet.go":     "// Package greet says hello.\npackage greet\n\nimport \"example.com/owner/tools/internal/word\"\n\n// Hello greets.\nfunc Hello() string { return word.Hello }\n",
		"internal/word/w.go": "package word\n\n// Hello is a word.\nconst Hello = \"hello\"\n",
		"css/a.css":          "a {}\n",
	})
	root := repotest.Project(t, "example.com/owner/app", map[string]string{"main.go": "package main\n\nimport \"example.com/owner/app/internal/tools/greet\"\n\nfunc main() { println(greet.Hello()) }\n"})

	if _, stderr := cli(t, 2, "get", "tools", "greet", "-C", root); !strings.Contains(stderr, "slipstock kit tools PATH-OR-URL") {
		t.Errorf("an unknown kit: %s", stderr)
	}
	cli(t, 0, "kit", "tools", repo)
	if out, _ := cli(t, 0, "list", "tools"); !strings.Contains(out, "greet") || !strings.Contains(out, "Says hello.") || !strings.Contains(out, "theme, 1 file") {
		t.Errorf("list:\n%s", out)
	}
	if _, stderr := cli(t, 2, "get", "-C", root, "tools", "greets"); !strings.Contains(stderr, `"greet"`) {
		t.Errorf("no suggestion: %s", stderr)
	}
	cli(t, 0, "get", "-C", root, "tools", "greet")
	repotest.GoBuild(t, root)
	cli(t, 0, "verify", "-C", root)

	word := filepath.Join(root, "internal/tools/internal/word/w.go")
	repotest.Files(t, root, map[string]string{"internal/tools/internal/word/w.go": strings.Replace(repotest.Read(t, root, "internal/tools/internal/word/w.go"), "\"hello\"", "\"good day\"", 1)})
	cli(t, 1, "verify", "-C", root)
	if out, _ := cli(t, 0, "verify", "-allow-edits", "-C", root); !strings.Contains(out, "2 match slipstock.lock, and 1 was edited or added here and is accepted.") {
		t.Errorf("verify -allow-edits:\n%s", out)
	}
	edited := repotest.Read(t, root, "internal/tools/internal/word/w.go")
	repotest.Files(t, root, map[string]string{"internal/tools/internal/word/w.go": edited + "/*\n>>>>>>> tools next\n*/\n"})
	if out, _ := cli(t, 1, "verify", "-allow-edits", "-C", root); !strings.Contains(out, "w.go still has conflict marks") {
		t.Errorf("marks: %s", out)
	}
	if _, stderr := cli(t, 1, "back", "tools", "-apply", "-C", root); !strings.Contains(stderr, "conflict marks") {
		t.Errorf("marks: %s", stderr)
	}
	repotest.Files(t, root, map[string]string{"internal/tools/internal/word/w.go": edited})
	out, _ := cli(t, 0, "back", "tools", "-C", root)
	if !strings.Contains(out, "--- a/internal/word/w.go") {
		t.Errorf("back:\n%s", out)
	}
	cli(t, 0, "back", "tools", "-apply", "-C", root)
	repotest.Commit(t, repo, nil)
	cli(t, 0, "get", "tools", "-C", root)
	cli(t, 0, "verify", "-C", root)
	if data, _ := os.ReadFile(word); !strings.Contains(string(data), "good day") {
		t.Error("the fix was lost on its way through the kit")
	}

	var report verify.Report
	out, _ = cli(t, 0, "verify", "-C", root, "-o", "json")
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.Files != 3 {
		t.Errorf("%v: %s", err, out)
	}
	var result project.Result
	out, _ = cli(t, 0, "tidy", "-C", root, "-n", "-o", "json")
	if err := json.Unmarshal([]byte(out), &result); err != nil || !result.DryRun {
		t.Errorf("%v: %s", err, out)
	}
}

func TestWrongCallsExplainThemselves(t *testing.T) {
	repotest.Home(t)
	empty := t.TempDir()
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"update"}, `"get"`},
		{[]string{"get"}, "Usage: slipstock get"},
		{[]string{"get", "-licence", "x", "y"}, "slipstock help get"},
		{[]string{"verify", "-o", "yaml"}, "text or json"},
		{[]string{"verify", "-C", empty}, "go mod init"},
		{[]string{"adopt", "tools"}, "-dir and -at"},
	} {
		if _, stderr := cli(t, 2, c.args...); !strings.Contains(stderr, c.want) {
			t.Errorf("slipstock %s says %q, without %q", strings.Join(c.args, " "), stderr, c.want)
		}
	}
	if out, _ := cli(t, 0); !strings.Contains(out, "slipstock get") {
		t.Errorf("overview:\n%s", out)
	}
	for _, c := range commands {
		if out, _ := cli(t, 0, "help", c.name); !strings.Contains(out, "slipstock "+c.name) {
			t.Errorf("help %s:\n%s", c.name, out)
		}
	}
}

func TestVersionSaysWhatWasBuilt(t *testing.T) {
	out, _ := cli(t, 0, "version")
	if !strings.HasPrefix(out, "slipstock ") || !strings.Contains(out, runtime.Version()) {
		t.Errorf("version: %q", out)
	}
	var answer versionAnswer
	out, _ = cli(t, 0, "version", "-o", "json")
	if err := json.Unmarshal([]byte(out), &answer); err != nil || answer.Version == "" {
		t.Errorf("%v: %s", err, out)
	}
	cli(t, 2, "version", "extra")
}

// A project copies the verify package and calls it from a test. This is that project.
func TestVerifyCanBeCopiedAndCalledFromATest(t *testing.T) {
	repotest.Home(t)
	files := map[string]string{"go.mod": "module github.com/geoffmilleraz/slipstock\n\ngo 1.26\n", "LICENSE.md": "x\n", "slipstock.json": `{"public": ["verify"], "license": "nearest"}`}
	for _, name := range []string{"LICENSE", "verify.go", "lock.go", "reveals.go", "verify_test.go"} {
		data, err := os.ReadFile(filepath.Join("verify", name))
		if err != nil {
			t.Fatal(err)
		}
		files["verify/"+name] = string(data)
	}
	cli(t, 0, "kit", "slipstock", repotest.Kit(t, files))
	root := repotest.Project(t, "github.com/someone/shop", map[string]string{
		"copies_test.go": "package shop\n\nimport (\n\t\"testing\"\n\n\t\"github.com/someone/shop/internal/slipstock/verify\"\n)\n\nfunc TestCopies(t *testing.T) {\n\treport, err := verify.Check(\".\")\n\tif err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif !report.OK() {\n\t\tt.Error(report)\n\t}\n}\n",
	})
	out, notes := cli(t, 0, "get", "-C", root, "slipstock", "verify", "-public", "-tests")
	if !strings.Contains(out, "slipstock: 1 of 1 packages") {
		t.Errorf("the answer does not say how much it shows:\n%s", out)
	}
	// verify has a license of its own, so the one of the whole project must not follow it.
	if _, err := os.Stat(filepath.Join(root, "internal/slipstock/LICENSE.md")); err == nil || !strings.Contains(repotest.Read(t, root, "internal/slipstock/verify/LICENSE"), "Apache License") {
		t.Errorf("the copy of verify must carry its own license and no other: %v", err)
	}
	if out, _ := cli(t, 0, "list", "-taken", "-C", root); !strings.Contains(out, "slipstock: 1 of 1 packages") || !strings.Contains(out, "  verify\n") {
		t.Errorf("list -taken:\n%s", out)
	}
	if notes != "Note: this project is public from now on. To undo that, change \"public\": true to false in slipstock.lock.\n" {
		t.Error(notes)
	}
	if !strings.Contains(out, "does not look for passwords, names or host names") {
		t.Errorf("the answer does not say what was not looked for:\n%s", out)
	}
	if out, _ := cli(t, 0, "verify", "-C", root); !strings.Contains(out, "Passwords, names and host names are not looked for.") {
		t.Errorf("verify:\n%s", out)
	}
	if _, stderr := cli(t, 2, "get", "-C", root, "-public=false"); !strings.Contains(stderr, "slipstock.lock") {
		t.Errorf("-public=false: %s", stderr)
	}
	// The advice works: the lock is still readable, and the project is private again.
	lock := repotest.Read(t, root, "slipstock.lock")
	repotest.Files(t, root, map[string]string{"slipstock.lock": strings.Replace(lock, `"public": true`, `"public": false`, 1)})
	if out, _ := cli(t, 0, "verify", "-C", root); strings.Contains(out, "not looked for") {
		t.Errorf("still public:\n%s", out)
	}
	repotest.Files(t, root, map[string]string{"slipstock.lock": lock})
	repotest.GoTest(t, root)
	// In a public project nobody can put more of a kit beside the copies, not even while edits are allowed.
	repotest.Files(t, root, map[string]string{"internal/slipstock/kit/kit.go": "package kit\n"})
	cli(t, 1, "verify", "-C", root, "-allow-edits")

	// Turning a project public changes only the lock, and the answer says so.
	empty := repotest.Project(t, "github.com/someone/other", nil)
	if out, _ := cli(t, 0, "get", "-public", "-C", empty); !strings.Contains(out, "slipstock.lock is written") {
		t.Errorf("get -public:\n%s", out)
	}
}
