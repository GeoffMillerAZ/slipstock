// Copyright 2026 Geoff Miller
// SPDX-License-Identifier: Apache-2.0

package verify

import (
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestVerifyKeepsOnlyOfflineStandardLibraryImports(t *testing.T) {
	allowed := map[string]bool{
		"bytes": true, "crypto/sha256": true, "encoding/hex": true, "encoding/json": true,
		"errors": true, "fmt": true, "io": true, "io/fs": true, "os": true,
		"path": true, "path/filepath": true, "regexp": true, "slices": true, "strings": true,
	}
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range file.Imports {
			path, err := strconv.Unquote(item.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if !allowed[path] {
				t.Errorf("%s imports %s; review offline use before adding it", name, path)
			}
		}
	}
}

func module(t *testing.T, public bool, copies map[string]string) string {
	t.Helper()
	root := t.TempDir()
	kit := Kit{Asked: []string{"a"}, Dir: "internal/tools", Files: map[string]string{}, Trim: "pkg/", Revision: "0", Version: "v1"}
	put(t, root, "go.mod", "module example.com/owner/app // the project\n\ngo 1.26\n")
	for name, content := range copies {
		kit.Files["pkg/"+name] = Hash([]byte(content))
		put(t, root, "internal/tools/"+name, content)
	}
	data, err := json.Marshal(Lock{Format: 1, Kits: map[string]Kit{"tools": kit}, Public: public, Allow: []string{"known" + "@company.org"}})
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, LockName, string(data))
	return root
}

func put(t *testing.T, root, name, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := errors.Join(os.MkdirAll(filepath.Dir(full), 0o755), os.WriteFile(full, []byte(content), 0o644)); err != nil {
		t.Fatal(err)
	}
}

func check(t *testing.T, dir string) []string {
	t.Helper()
	report, err := Check(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := []string{}
	for _, p := range report.Problems {
		found = append(found, p.Kind+" "+p.File)
	}
	slices.Sort(found)
	return found
}

func TestCheckFindsEveryKindOfDamage(t *testing.T) {
	root := module(t, false, map[string]string{"a/a.go": "package a\n", "a/b.go": "package a\n", "a/c.go": "package a\n", "a/testdata/go.mod": "module x\n"})
	if found := check(t, filepath.Join(root, "internal")); len(found) != 0 {
		t.Fatalf("a fresh copy has problems: %q", found)
	}
	put(t, root, "internal/tools/a/a.go", "package a // edited\n")
	if err := errors.Join(
		os.Remove(filepath.Join(root, "internal/tools/a/b.go")),
		os.Remove(filepath.Join(root, "internal/tools/a/c.go")),
		os.Symlink("a.go", filepath.Join(root, "internal/tools/a/c.go")),
	); err != nil {
		t.Fatal(err)
	}
	put(t, root, "internal/tools/a/mine.go", "package a\n")
	put(t, root, "internal/tools/a/go.mod", "module y\n")
	put(t, root, WorkDir+"/journal.json", "[]")
	want := []string{
		"added internal/tools/a/mine.go", "edited internal/tools/a/a.go", "interrupted " + WorkDir,
		"link internal/tools/a/c.go", "missing internal/tools/a/b.go", "module internal/tools/a/go.mod",
	}
	if found := check(t, root); !slices.Equal(found, want) {
		t.Errorf("got  %q\nwant %q", found, want)
	}
}

func TestConflictMarksNeverPass(t *testing.T) {
	root := module(t, false, map[string]string{"a/a.go": "package a\n", "a/fixture.txt": "<<<<<<< this project\n"})
	if found := check(t, root); len(found) != 0 {
		t.Fatalf("what the kit wrote is not a problem: %q", found)
	}
	// Either end of a mark counts, also with the line ends of Windows.
	put(t, root, "internal/tools/a/a.go", "package a\r\n<<<<<<< this project\r\n")
	put(t, root, "internal/tools/a/mine.css", ">>>>>>> tools v2\n")
	report, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	accepted := report.Except(Edited, Added)
	kinds := []string{}
	for _, p := range accepted.Problems {
		kinds = append(kinds, p.Kind+" "+p.File)
	}
	if want := []string{"conflict internal/tools/a/a.go", "conflict internal/tools/a/mine.css"}; !slices.Equal(kinds, want) {
		t.Errorf("got  %q\nwant %q", kinds, want)
	}
	if len(accepted.Accepted) != 2 {
		t.Errorf("accepted %v", accepted.Accepted)
	}
}

func TestKeysAndTokensAreReportedWithoutBeingRepeated(t *testing.T) {
	// The texts are put together here, so that no scanner takes this file for a leak.
	body := strings.Repeat("a1B2", 12)
	for _, text := range []string{
		"gh" + "p_" + body, "github" + "_pat_" + body, `"\ngh` + "o_" + body + `"`, "gl" + "pat-" + body, "AK" + "IA" + "ABCDEFGHIJKLMNOP",
		"xo" + "xb-1234567890-" + body, "AI" + "za" + body[:35], "sk" + "_live_" + body, "sk" + "-proj-" + body, "np" + "m_" + body[:36],
		"-----BEGIN " + "PRIVATE KEY-----", "-----BEGIN " + "OPENSSH PRIVATE KEY-----",
	} {
		found := Rules{Module: "example.com/app"}.Scan("a.go", []byte("key = "+text+"\n"))
		if len(found) != 1 {
			t.Errorf("%s: %v", text, found)
			continue
		}
		if !strings.HasPrefix(text, "-----") && strings.Contains(found[0].Text, body[:12]) {
			t.Errorf("the report repeats the token: %s", found[0].Text)
		}
	}
	allowed := "gh" + "p_" + body
	for _, text := range []string{
		allowed, "AK" + "IAIOSFODNN7" + "EXAMPLE", "-----BEGIN PUBLIC KEY-----", "task-proj-" + "management-of-every-board-and-its-columns",
		"the gh" + "p_ prefix",
	} {
		if found := (Rules{Module: "example.com/app", Allow: []string{allowed}}).Scan("a.go", []byte(text)); len(found) > 0 {
			t.Errorf("%s is reported: %v", text, found)
		}
	}
}

func TestCheckWithoutALock(t *testing.T) {
	root := t.TempDir()
	put(t, root, "go.mod", "module example.com/x\n")
	if _, err := Check(root); !errors.Is(err, ErrNoLock) {
		t.Errorf("got %v", err)
	}
}

func TestPublicRules(t *testing.T) {
	// The texts are put together here, so this file passes the same check when a project copies it.
	at, home, git := "@", "/"+"Users/", "github"+".com/"
	for _, c := range []struct {
		text   string
		reveal bool
	}{
		{"mail someone" + at + "company.org", true},
		{"mail known" + at + "company.org", false},
		{"mail someone" + at + "example.com", false},
		{"open " + home + "ada/code", true},
		{"open file://" + home + "ada/code", true},
		{"open " + home + "me/code", false},
		{"open /" + "home/ada/.config", true},
		{"open C:" + `\Users\ada\x`, true},
		{"see https://example.org/" + "home/page", false},
		{"see " + git + "owner/other", true},
		{"clone git" + at + git[:len(git)-1] + ":owner/other.git", true},
		{"see " + git + "someone/tools", true},
		{"see " + git + "someone/else", false},
		{"see " + git + "owner/app/internal", false},
	} {
		root := module(t, true, map[string]string{"a/a.go": "package a\n\n// " + c.text + "\n"})
		put(t, root, "go.mod", "module "+git+"owner/app\n")
		if found := check(t, root); (len(found) > 0) != c.reveal {
			t.Errorf("%s: %q", c.text, found)
		}
		// A project that is not public may say all of this.
		root = module(t, false, map[string]string{"a/a.go": "// " + c.text})
		if found := check(t, root); len(found) != 0 {
			t.Errorf("not public, %s: %q", c.text, found)
		}
	}
}

func TestPublicProjectMustNotNeedAFolderOutsideIt(t *testing.T) {
	root := module(t, true, map[string]string{"a/a.go": "package a\n"})
	put(t, root, "go.mod", "module example.com/owner/app\n\nreplace example.net/lib => ../lib\n")
	if found := check(t, root); !slices.Equal(found, []string{"reveals go.mod"}) {
		t.Errorf("got %q", found)
	}
}

func TestAnAddressInsideAnAddressIsReported(t *testing.T) {
	r := Rules{Module: "github.com/me/app", Kits: []string{"tools"}}
	for _, text := range []string{
		"https://pkg.go.dev/github.com/me/private/x", "https://goreportcard.com/badge/github.com/acme/tools", "ssh://git@github.com:22/me/private",
		`"\tgithub.com/me/private v1"`, "https://www.github.com/me/private",
	} {
		if len(r.Scan("a.go", []byte(text))) == 0 {
			t.Errorf("%s is not reported", text)
		}
	}
	for _, text := range []string{"icon" + "@2x.png", `"see\n` + `@AGENTS.md"`, "https://pkg.go.dev/github.com/me/app/x"} {
		if found := r.Scan("a.go", []byte(text)); len(found) > 0 {
			t.Errorf("%s is reported: %v", text, found)
		}
	}
}
