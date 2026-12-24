// Command slipstock copies the parts of a private Go kit that a project uses into that project, keeps them
// current and sends fixes back.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/geoffmilleraz/slipstock/kit"
	"github.com/geoffmilleraz/slipstock/project"
)

const (
	exitOK      = 0
	exitProblem = 1 // it checked and found a problem
	exitFailed  = 2 // it could not run, or was called wrongly
)

type app struct {
	out, err io.Writer
	dir      string
	json     bool
	flags    *flag.FlagSet
}

type command struct {
	name    string
	usage   string
	summary string
	help    string
	setup   func(a *app) func(args []string) (int, error)
}

// errUsage asks for the command's usage line after the message.
type errUsage struct{ text string }

func (e *errUsage) Error() string { return e.text }

func usage(format string, args ...any) error { return &errUsage{fmt.Sprintf(format, args...)} }

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	a := &app{out: stdout, err: stderr, dir: "."}
	if len(args) == 0 || args[0] == "help" && len(args) == 1 || args[0] == "-h" || args[0] == "-help" || args[0] == "--help" {
		fmt.Fprint(stdout, overview())
		return exitOK
	}
	if args[0] == "help" {
		args = []string{args[1], "-h"}
	}
	cmd := find(args[0])
	if cmd == nil {
		fmt.Fprintf(stderr, "slipstock: there is no command %q%s See all commands with: slipstock help\n", args[0], closest(args[0]))
		return exitFailed
	}
	a.flags = flag.NewFlagSet(cmd.name, flag.ContinueOnError)
	a.flags.SetOutput(io.Discard)
	output := a.flags.String("o", "text", "`FORMAT` of the answer: text or json")
	a.flags.StringVar(&a.dir, "C", ".", "work on the project in `FOLDER`")
	action := cmd.setup(a)
	rest, err := parseFlags(a.flags, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, cmd.manual(a.flags))
		return exitOK
	}
	if err == nil && *output != "text" && *output != "json" {
		err = usage("-o is text or json, not %q", *output)
	} else if err != nil {
		err = usage("%v", err)
	}
	code := exitFailed
	if err == nil {
		a.json = *output == "json"
		code, err = action(rest)
	}
	if err == nil {
		return code
	}
	fmt.Fprintf(stderr, "slipstock %s: %s\n", cmd.name, clean(err.Error()))
	var wrong *errUsage
	if errors.As(err, &wrong) {
		fmt.Fprintf(stderr, "Usage: slipstock %s\nSee more with: slipstock help %s\n", cmd.usage, cmd.name)
	}
	var found *project.Problem
	if errors.As(err, &found) {
		return exitProblem
	}
	return exitFailed
}

// parseFlags accepts flags before, between and after the other arguments.
func parseFlags(flags *flag.FlagSet, args []string) ([]string, error) {
	rest := []string{}
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		left := flags.Args()
		if len(left) == 0 {
			return rest, nil
		}
		if used := len(args) - len(left); used > 0 && args[used-1] == "--" {
			return append(rest, left...), nil
		}
		rest, args = append(rest, left[0]), left[1:]
	}
}

func find(name string) *command {
	for i := range commands {
		if commands[i].name == name {
			return &commands[i]
		}
	}
	return nil
}

func closest(name string) string {
	other := map[string]string{
		"add": "get", "update": "get", "upgrade": "get", "install": "get", "remove": "tidy", "check": "verify", "status": "verify",
		"ls": "list", "kits": "kit", "push": "back", "init": "adopt", "vendor": "get",
	}[name]
	for _, c := range commands {
		if other == "" && len(name) > 1 && (strings.HasPrefix(c.name, name) || strings.HasPrefix(name, c.name)) {
			other = c.name
		}
	}
	if other == "" {
		return "."
	}
	return fmt.Sprintf(". Did you mean %q?", other)
}

func overview() string {
	var b strings.Builder
	b.WriteString(`slipstock copies the packages you use from a private Go kit into your project, under the project's own import path.
The project then builds offline and for everyone, and holds nothing else of the kit.

For example:

  slipstock kit toolkit ~/code/toolkit       say once where the kit lives on this machine
  slipstock get toolkit table                copy a package and what it needs
  slipstock verify                           check the copies, offline

Commands:

`)
	for _, c := range commands {
		fmt.Fprintf(&b, "  %-8s %s\n", c.name, c.summary)
	}
	b.WriteString(`
Read about one with: slipstock help COMMAND
Every command takes -o json for programs. Exit codes: 0 worked, 1 found a problem, 2 could not run.
`)
	return b.String()
}

func (c *command) manual(flags *flag.FlagSet) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\nUsage: slipstock %s\n\n%s\n\nFlags:\n\n", c.summary, c.usage, strings.TrimSpace(c.help))
	flags.VisitAll(func(f *flag.Flag) {
		value, text := flag.UnquoteUsage(f)
		fmt.Fprintf(&b, "  %-18s %s\n", strings.TrimSpace("-"+f.Name+" "+value), text)
	})
	return b.String()
}

func (a *app) print(value any, text func()) error {
	if a.json {
		encoder := json.NewEncoder(a.out)
		encoder.SetIndent("", "  ")
		encoder.SetEscapeHTML(false)
		return encoder.Encode(value)
	}
	text()
	return nil
}

func (a *app) printf(format string, args ...any) {
	fmt.Fprint(a.out, clean(fmt.Sprintf(format, args...)))
}

func (a *app) notes(notes []string) {
	for _, note := range notes {
		fmt.Fprintf(a.err, "Note: %s.\n", strings.TrimSuffix(clean(note), "."))
	}
}

// clean removes control characters, because names and texts come from repositories.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

func (a *app) open() (*project.Project, error) {
	registry, err := kit.UserRegistry()
	if err != nil {
		return nil, err
	}
	return project.Open(a.dir, registry)
}

func splitRevision(arg string) (name, revision string) {
	name, revision, _ = strings.Cut(arg, "@")
	return name, revision
}

type texts []string

func (t *texts) String() string { return strings.Join(*t, ",") }

func (t *texts) Set(value string) error {
	if value == "" {
		return errors.New("the text is empty")
	}
	*t = append(*t, value)
	return nil
}

var commands []command

func init() {
	commands = []command{
		{"get", "get KIT[@REVISION] [PACKAGE...]", "Copy packages and everything of the kit they need, or update a kit.", `
For example, take two packages, and later move everything from that kit to the commit that is checked out there:

  slipstock get toolkit table web/tableview
  slipstock get toolkit

A package is named by its path in the kit, and so is a single file that is not Go. Write PACKAGE@none for
one you no longer want. REVISION is a commit, a tag or a branch. Without it, a new kit starts at the commit that
is checked out, or at the main branch when the kit is known by its address. With packages and no revision, a kit
that is already here keeps its revision.

Your own edits to copies survive an update. Where you and the kit changed the same lines, nothing is written
until you run it again with -merge and settle the conflict marks.

A public project can only take what the kit's owner lists under "public" in the kit's slipstock.json. The answer
ends with how much of the kit the project shows. No command makes a project private again: change
"public": true to false in slipstock.lock.

  slipstock get -public                          this project is public from now on
  slipstock get -public -allow info@example.org  and may show this text`, (*app).get},
		{"tidy", "tidy", "Copy what the project imports and is missing, and remove what nothing uses.", `
For example, after you change some imports:

  slipstock tidy -n
  slipstock tidy

It works at the revisions in slipstock.lock. Commands and parts that you asked for by name stay, because nothing
can import them. A copy that you edited is never removed.`, (*app).tidy},
		{"verify", "verify", "Check the copies, offline and without the kit.", `
For example, in continuous integration:

  slipstock verify

It exits with 1 when a copy was edited, is missing or was added by hand. -allow-edits accepts edits, but never
a file with conflict marks. In a public project it also reports folders of somebody's machine, email addresses,
addresses of private repositories, private keys and access tokens of common shapes. It does not look for
passwords, names or host names. A test can make the same check without slipstock installed: see the package
github.com/geoffmilleraz/slipstock/verify.`, (*app).verify},
		{"diff", "diff [KIT]", "Show your edits to copies as a patch.", `
For example, see what you changed, and then what an update would change:

  slipstock diff
  slipstock diff toolkit -update main`, (*app).diff},
		{"back", "back KIT", "Turn your edits into a patch for the kit.", `
For example, look at the patch, put it into the kit's checkout, commit it there and update:

  slipstock back toolkit
  slipstock back toolkit -apply
  slipstock get toolkit

The patch has the kit's own paths and imports. -apply changes files in the kit's checkout and commits nothing.`, (*app).back},
		{"list", "list [KIT[@REVISION]]", "Show a kit's packages and what each brings along.", `
For example, see the kits, and then the packages of one:

  slipstock list
  slipstock list toolkit
  slipstock list -taken            what this project has of each kit`, (*app).list},
		{"why", "why PACKAGE", "Show the shortest chain of imports that brings a package in.", `
For example:

  slipstock why web/theme
  slipstock why cuelang.org/go

It reads only the project, so it needs no kit.`, (*app).why},
		{"kit", "kit [NAME PATH-OR-URL]", "Say where a kit lives on this machine, or show the ones that are known.", `
For example:

  slipstock kit toolkit ~/code/toolkit
  slipstock kit toolkit git@github.com:me/toolkit.git

A path is a git checkout. Only its commits are read, never its uncommitted files. SLIPSTOCK_KITS=name=path,name=path
does the same for one run. The place is stored on this machine and never in a project.`, (*app).kit},
		{"adopt", "adopt KIT -dir FOLDER -at REVISION", "Take over copies that were made without slipstock.", `
For example, copies that somebody made by hand from commit 1a2b3c4:

  slipstock adopt toolkit -dir internal/kit -at 1a2b3c4

It writes slipstock.lock and changes no copy. It shows which copies differ from the kit, so those edits can go back
with slipstock back. A file that no package needs stays until you drop it.`, (*app).adopt},
		{"version", "version", "Show which version of slipstock this is.", `
For example:

  slipstock version

It is the tag or the commit that the Go command built. A program built without that information says (devel).`, (*app).version},
	}
}
