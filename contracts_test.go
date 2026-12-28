package main

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geoffmilleraz/slipstock/internal/repotest"
)

func TestReadingAndCopyingDoNotWriteToTheKitOrRunItsFiles(t *testing.T) {
	repotest.Home(t)
	marker := filepath.Join(t.TempDir(), "ran")
	repo := repotest.Kit(t, map[string]string{
		"go.mod":            "module example.com/owner/tools\n\ngo 1.26\n",
		"LICENSE":           "Example license.\n",
		".gitattributes":    "*.go filter=marker\n",
		"greet/greet.go":    "package greet\n\nconst Hello = \"hello\"\n",
		"greet/generate.go": "//go:build ignore\n\n//go:generate sh -c 'printf ran > " + marker + "'\npackage greet\n",
	})
	repotest.Git(t, repo, "config", "filter.marker.smudge", "printf ran > '"+marker+"'")
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nprintf ran > '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := repotest.Snapshot(t, repo)
	root := repotest.Project(t, "example.com/owner/app", map[string]string{
		"main.go": "package main\n\nimport _ \"example.com/owner/app/internal/tools/greet\"\n",
	})
	cli(t, 0, "kit", "tools", repo)
	cli(t, 0, "list", "tools")
	cli(t, 0, "get", "tools", "greet", "-C", root)
	cli(t, 0, "tidy", "-C", root)
	cli(t, 0, "verify", "-C", root)
	cli(t, 0, "list", "-taken", "-C", root)
	cli(t, 0, "why", "greet", "-C", root)
	cli(t, 0, "diff", "tools", "-C", root)
	cli(t, 0, "back", "tools", "-C", root)
	if after := repotest.Snapshot(t, repo); !maps.Equal(before, after) {
		t.Errorf("the kit checkout changed: before %v, after %v", before, after)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("a kit file or hook ran: %v", err)
	}
}

func TestExitCodesAndStreamsForAnswersNotesAndProblems(t *testing.T) {
	repotest.Home(t)
	repo := repotest.Kit(t, map[string]string{
		"go.mod":         "module example.com/owner/tools\n\ngo 1.26\n",
		"LICENSE":        "Example license.\n",
		"greet/greet.go": "package greet\n",
	})
	root := repotest.Project(t, "example.com/owner/app", nil)
	if out, notes := cli(t, 0, "kit", "tools", repo); out == "" || notes != "" {
		t.Errorf("kit: answer %q, notes %q", out, notes)
	}
	if out, notes := cli(t, 0, "get", "tools", "greet", "-C", root); !strings.Contains(out, "greet") || notes != "" {
		t.Errorf("get: answer %q, notes %q", out, notes)
	}
	if out, notes := cli(t, 0, "diff", "tools", "-C", root); out != "" || !strings.Contains(notes, "no edits") {
		t.Errorf("empty diff: answer %q, notes %q", out, notes)
	}
	file := filepath.Join(root, "internal", "tools", "greet", "greet.go")
	if err := os.WriteFile(file, []byte("package greet // edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, notes := cli(t, 1, "verify", "-C", root); !strings.Contains(out, "edited") || notes != "" {
		t.Errorf("verify problem: answer %q, notes %q", out, notes)
	}
	before := repotest.Snapshot(t, root)
	if out, notes := cli(t, 2, "get", "-C", root, "tools", "missing"); out != "" || !strings.Contains(notes, "missing") {
		t.Errorf("invalid get: answer %q, notes %q", out, notes)
	}
	if after := repotest.Snapshot(t, root); !maps.Equal(before, after) {
		t.Error("the failed get changed the project")
	}
}
