package main

import (
	"errors"
	"flag"
	"fmt"
	"path"
	"runtime/debug"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/geoffmilleraz/slipstock/kit"
	"github.com/geoffmilleraz/slipstock/project"
	"github.com/geoffmilleraz/slipstock/verify"
)

func (a *app) get() func([]string) (int, error) {
	var options project.GetOptions
	var allow texts
	a.flags.BoolVar(&options.DryRun, "n", false, "show what would change and change nothing")
	a.flags.BoolVar(&options.Merge, "merge", false, "write conflict marks where you and the kit changed the same lines")
	a.flags.BoolVar(&options.Tests, "tests", false, "copy the kit's tests as well, from now on")
	a.flags.BoolVar(&options.Public, "public", false, "treat this project as public, from now on")
	a.flags.StringVar(&options.Dir, "dir", "", "`FOLDER` for the copies, instead of internal/KIT")
	a.flags.Var(&allow, "allow", "a `TEXT` that a public project may show. Repeat it for more")
	return func(args []string) (int, error) {
		options.Allow = allow
		off := false
		a.flags.Visit(func(f *flag.Flag) { off = off || f.Name == "public" && !options.Public })
		if off {
			return 0, usage("-public=false does nothing. To make a project private again, change \"public\": true to false in slipstock.lock")
		}
		if len(args) == 0 && !options.Public && len(allow) == 0 {
			return 0, usage("name a kit")
		}
		p, err := a.open()
		if err != nil {
			return 0, err
		}
		name, revision := "", ""
		if len(args) > 0 {
			name, revision = splitRevision(args[0])
			args = args[1:]
		}
		result, err := p.Get(name, revision, args, options)
		return a.changed(result, err)
	}
}

func (a *app) tidy() func([]string) (int, error) {
	var options project.Options
	a.flags.BoolVar(&options.DryRun, "n", false, "show what would change and change nothing")
	a.flags.BoolVar(&options.Merge, "merge", false, "write conflict marks where you and the kit changed the same lines")
	return func(args []string) (int, error) {
		if len(args) > 0 {
			return 0, usage("tidy takes no arguments")
		}
		p, err := a.open()
		if err != nil {
			return 0, err
		}
		result, err := p.Tidy(options)
		return a.changed(result, err)
	}
}

func (a *app) changed(r *project.Result, err error) (int, error) {
	if err != nil {
		if r != nil {
			a.notes(r.Notes)
		}
		return 0, err
	}
	err = a.print(r, func() {
		for _, k := range r.Kits {
			version := k.Version
			if k.Before != "" {
				version = k.Before + " to " + k.Version
			}
			a.printf("%s %s\n", k.Kit, version)
			if k.Files == 0 {
				a.printf("  Nothing uses it any more.\n")
				continue
			}
			a.printf("  %s, %s in %s\n", count(len(k.Packages), "package"), count(k.Files, "file"), k.Dir)
			imports := slices.DeleteFunc(slices.Clone(k.Asked), func(asked string) bool { return !kit.IsPackage(asked) })
			for _, dir := range imports[:min(8, len(imports))] {
				a.printf("  import %q\n", path.Join(k.Import, verify.TrimPath(k.Trim, dir)))
			}
			if len(imports) > 8 {
				a.printf("  and %d more\n", len(imports)-8)
			}
		}
		if len(r.Kits) > 0 {
			a.printf("\n")
		}
		changed := len(r.Changed) + len(r.Merged) + r.Marked
		if len(r.Added)+changed+len(r.Removed) == 0 {
			switch {
			case !r.Lock:
				a.printf("No file changes.\n")
			case r.DryRun:
				a.printf("No copy changes. This would change slipstock.lock.\n")
			default:
				a.printf("No copy changes. slipstock.lock is written.\n")
			}
		} else {
			verb := ""
			if r.DryRun {
				verb = "This would change the project: "
			}
			marks := ""
			if r.Marked > 0 {
				marks = fmt.Sprintf(", %d of them with conflict marks", r.Marked)
			}
			a.printf("%s%d added, %d changed%s, %d removed (%d lines in, %d lines out).\n", verb, len(r.Added), changed, marks, len(r.Removed), r.LinesAdded, r.LinesRemoved)
		}
		if r.DryRun {
			a.files("Add", r.Added)
			a.files("Change", r.Changed)
			a.files("Remove", r.Removed)
		}
		a.files("Your edit and the kit's change, merged", r.Merged)
		a.files("Edited here, and unchanged in the kit", r.Kept)
		a.files("Conflicts to settle", r.Conflicts)
		if len(r.Left) > 0 {
			a.printf("\nTests that stay in the kit:\n")
			take := []string{}
			for _, left := range r.Left {
				a.printf("  %s: %s\n", left.File, left.Why)
				if left.Take != "" && !slices.Contains(take, left.Take) {
					take = append(take, left.Take)
				}
			}
			for _, what := range take {
				a.printf("Bring what they need with: slipstock get %s\n", what)
			}
		}
		if len(r.Modules) > 0 {
			a.printf("\nThe copies need modules that go.mod does not have yet, or not new enough. Run:\n  go get")
			for _, need := range r.Modules {
				version := need.Version
				if version == "" {
					version = "latest"
				}
				a.printf(" %s@%s", need.Module, version)
			}
			a.printf("\n")
		}
		for _, s := range r.Shown {
			a.files("New for everyone to read, from "+s.Kit, s.New)
		}
		if len(r.Shown) > 0 {
			a.printf("\nThis public project shows:\n")
		}
		for _, s := range r.Shown {
			a.printf("  %s\n", share(s))
		}
		if len(r.Shown) > 0 {
			a.printf("Read what is new before you publish it. slipstock does not look for passwords, names or host names.\n")
		}
	})
	a.notes(r.Notes)
	if len(r.Conflicts) > 0 {
		return exitProblem, err
	}
	return exitOK, err
}

// share says how much of a kit is shown.
func share(s project.Shown) string {
	if s.OfPackages == 0 {
		return fmt.Sprintf("%s: %s", s.Kit, count(len(s.Packages), "package"))
	}
	return fmt.Sprintf("%s: %s of %s packages, %s of %s lines", s.Kit, thousands(len(s.Packages)), thousands(s.OfPackages), thousands(s.Lines), thousands(s.OfLines))
}

func thousands(n int) string {
	text := fmt.Sprint(n)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

func (a *app) files(title string, files []string) {
	if len(files) == 0 {
		return
	}
	a.printf("\n%s:\n", title)
	for _, file := range files {
		a.printf("  %s\n", file)
	}
}

func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func (a *app) verify() func([]string) (int, error) {
	edits := a.flags.Bool("allow-edits", false, "accept files that were edited here, or added in a project that is not public")
	return func(args []string) (int, error) {
		if len(args) > 0 {
			return 0, usage("verify takes no arguments. Name another project with -C FOLDER")
		}
		report, err := verify.Check(a.dir)
		if err != nil {
			return 0, err
		}
		if *edits {
			report = report.Except(verify.Edited)
			if !report.Public {
				report = report.Except(verify.Added)
			}
		}
		err = a.print(report, func() {
			if report.OK() {
				a.printf("%s\n", matched(report))
				if report.Public {
					a.printf("Found in them: no home folder, email address, private key, access token or repository of the kits\n" +
						"or of this project's owner. Passwords, names and host names are not looked for.\n")
				}
				return
			}
			a.printf("%s\n", report)
		})
		if !report.OK() {
			return exitProblem, err
		}
		return exitOK, err
	}
}

// matched says how a check that passed went, with the edits that were accepted.
func matched(report verify.Report) string {
	files := map[string]bool{}
	for _, p := range report.Accepted {
		files[p.File] = true
	}
	all := count(report.Files, "copied file") + " from " + count(report.Kits, "kit")
	if len(files) == 0 {
		return all + " match slipstock.lock."
	}
	same, verb := report.Files-len(files), "match"
	if same == 1 {
		verb = "matches"
	}
	accepted := "were edited or added here and are accepted"
	if len(files) == 1 {
		accepted = "was edited or added here and is accepted"
	}
	return fmt.Sprintf("%s: %d %s slipstock.lock, and %d %s.", all, same, verb, len(files), accepted)
}

func (a *app) diff() func([]string) (int, error) {
	update := a.flags.String("update", "", "show instead what an update of KIT to `REVISION` would change")
	return func(args []string) (int, error) {
		if len(args) > 1 || *update != "" && len(args) == 0 {
			return 0, usage("name one kit")
		}
		p, err := a.open()
		if err != nil {
			return 0, err
		}
		if *update != "" {
			patch, result, err := p.DiffUpdate(args[0], *update)
			if err != nil {
				return 0, err
			}
			err = a.print(patch, func() { fmt.Fprint(a.out, patch.Text) })
			a.notes(patch.Notes)
			if len(result.Conflicts) > 0 {
				a.notes([]string{"these files would conflict: " + strings.Join(result.Conflicts, ", ")})
			}
			return exitOK, err
		}
		name := ""
		if len(args) == 1 {
			name = args[0]
		}
		patch, err := p.Diff(name)
		return a.patch(patch, err)
	}
}

func (a *app) patch(patch *project.Patch, err error) (int, error) {
	if err != nil {
		return 0, err
	}
	// The patch goes out byte for byte, because git apply reads it.
	err = a.print(patch, func() { fmt.Fprint(a.out, patch.Text) })
	a.notes(patch.Notes)
	if patch.Empty() && !a.json {
		fmt.Fprintln(a.err, "The copies have no edits.")
	}
	return exitOK, err
}

func (a *app) back() func([]string) (int, error) {
	apply := a.flags.Bool("apply", false, "change the files in the kit's checkout, without a commit")
	return func(args []string) (int, error) {
		if len(args) != 1 {
			return 0, usage("name one kit")
		}
		p, err := a.open()
		if err != nil {
			return 0, err
		}
		if !*apply {
			patch, err := p.Back(args[0])
			return a.patch(patch, err)
		}
		patch, err := p.BackApply(args[0])
		if err != nil {
			return 0, err
		}
		if patch.Empty() {
			return a.patch(patch, nil)
		}
		err = a.print(patch, func() {
			a.printf("%s now has the edits of %s. Look at them, test and commit there, and then run: slipstock get %s\n",
				patch.Applied, count(len(patch.Edited)+len(patch.Added), "file"), args[0])
		})
		a.notes(patch.Notes)
		return exitOK, err
	}
}

type versionAnswer struct {
	Version string `json:"version"`
	Go      string `json:"go,omitempty"` // the Go that built it
}

// buildVersion is what the Go command recorded in the program: the tag or commit that "go install" built.
func buildVersion() versionAnswer {
	answer := versionAnswer{Version: "(devel)"}
	if info, ok := debug.ReadBuildInfo(); ok {
		answer.Go = info.GoVersion
		if info.Main.Version != "" {
			answer.Version = info.Main.Version
		}
	}
	return answer
}

func (a *app) version() func([]string) (int, error) {
	return func(args []string) (int, error) {
		if len(args) > 0 {
			return 0, usage("version takes no arguments")
		}
		v := buildVersion()
		return exitOK, a.print(v, func() { a.printf("slipstock %s, built with %s\n", v.Version, v.Go) })
	}
}

type kitRow struct {
	Name    string `json:"name"`
	Place   string `json:"place,omitempty"`
	Here    string `json:"here,omitempty"`    // the version in this project
	Folder  string `json:"folder,omitempty"`  // where the copies are
	Problem string `json:"problem,omitempty"` // why the kit cannot be read
}

func (a *app) kits(withProject bool) (int, error) {
	registry, err := kit.UserRegistry()
	if err != nil {
		return 0, err
	}
	rows := []kitRow{}
	copies := map[string]verify.Kit{}
	if withProject {
		root, err := verify.Root(a.dir)
		if err == nil {
			lock, lockErr := verify.ReadLock(root)
			if lockErr != nil && !errors.Is(lockErr, verify.ErrNoLock) {
				return 0, lockErr
			}
			copies = lock.Kits
		}
	}
	names := registry.Names()
	for name := range copies {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		row := kitRow{Name: name, Here: copies[name].Version, Folder: copies[name].Dir}
		row.Place, _ = registry.Place(name)
		if row.Place == "" {
			row.Problem = "not known on this machine"
		}
		rows = append(rows, row)
	}
	return exitOK, a.print(rows, func() {
		if len(rows) == 0 {
			a.printf("No kit is known on this machine. Say where one lives with: slipstock kit NAME PATH-OR-URL\n")
			return
		}
		table := [][]string{{"KIT", "PLACE", "HERE"}}
		for _, row := range rows {
			here := "-"
			if row.Here != "" {
				here = row.Here + " in " + row.Folder
			}
			table = append(table, []string{row.Name, or(row.Place, row.Problem), here})
		}
		if !withProject {
			for i := range table {
				table[i] = table[i][:2]
			}
		}
		a.table(table)
	})
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (a *app) taken(args []string) (int, error) {
	p, err := a.open()
	if err != nil {
		return 0, err
	}
	shown, err := p.Shown(strings.Join(args, ""))
	if err != nil {
		return 0, err
	}
	err = a.print(shown, func() {
		if len(shown) == 0 {
			a.printf("This project has no copies.\n")
		}
		for _, s := range shown {
			a.printf("%s\n", share(s))
			for _, dir := range s.Packages {
				a.printf("  %s\n", dir)
			}
		}
	})
	for _, s := range shown {
		if s.Problem != "" {
			a.notes([]string{"the size of " + s.Kit + " is not known here: " + s.Problem})
		}
	}
	return exitOK, err
}

func (a *app) list() func([]string) (int, error) {
	taken := a.flags.Bool("taken", false, "show instead which packages this project has, and how much of the kit that is")
	return func(args []string) (int, error) {
		if len(args) > 1 {
			return 0, usage("name one kit")
		}
		if *taken {
			return a.taken(args)
		}
		if len(args) == 0 {
			return a.kits(true)
		}
		registry, err := kit.UserRegistry()
		if err != nil {
			return 0, err
		}
		name, revision := splitRevision(args[0])
		k, err := registry.Load(name, revision)
		if err != nil {
			return 0, err
		}
		weights, err := k.List()
		if err != nil {
			return 0, err
		}
		type part struct {
			Name  string `json:"name"`
			Files int    `json:"files"`
		}
		parts := []part{}
		for _, name := range k.PartNames() {
			files, err := k.Part(name)
			if err != nil {
				return 0, err
			}
			parts = append(parts, part{name, len(files)})
		}
		answer := struct {
			Kit      string       `json:"kit"`
			Version  string       `json:"version"`
			Revision string       `json:"revision"`
			Packages []kit.Weight `json:"packages"`
			Parts    []part       `json:"parts"`
		}{k.Name, k.Version, k.Revision, weights, parts}
		err = a.print(answer, func() {
			a.printf("%s %s: %s that a project can import. Each row counts the package and all it brings along.\nInternal packages and commands have no row, although a public project's share counts them.\n\n", k.Name, k.Version, count(len(weights), "package"))
			table := [][]string{{"PACKAGE", "PACKAGES", "LINES", "MODULES", "PURPOSE"}}
			broken := []string{}
			for _, w := range weights {
				if w.Problem != "" {
					first, _, _ := strings.Cut(w.Problem, "\n")
					broken = append(broken, verify.TrimPath(k.Spec.Trim, w.Package)+": "+first)
					continue
				}
				purpose := w.Purpose
				if !w.Public && !k.OffersNothing() {
					closed := "[not public] "
					if len(w.Unlisted) > 0 {
						need := []string{}
						for _, name := range w.Unlisted {
							need = append(need, verify.TrimPath(k.Spec.Trim, name))
						}
						closed = "[not public until " + strings.Join(need, ", ") + " is listed] "
						if len(need) > 1 {
							closed = strings.Replace(closed, " is listed]", " are listed]", 1)
						}
					}
					purpose = closed + purpose
				}
				if len(w.Kits) > 0 {
					purpose = "[needs " + strings.Join(w.Kits, ", ") + "] " + purpose
				}
				table = append(table, []string{
					verify.TrimPath(k.Spec.Trim, w.Package), fmt.Sprint(w.Packages), fmt.Sprint(w.Lines), fmt.Sprint(len(w.Modules)), shorten(purpose, 100),
				})
			}
			a.table(table, 1, 2, 3)
			if k.OffersNothing() {
				a.printf("\nA public project can take none of them. The kit's owner lists under \"public\" in %s what it may take.\n", kit.SpecName)
			}
			if len(parts) > 0 {
				a.printf("\nParts, which are files without a Go package:\n")
				for _, p := range parts {
					a.printf("  %s, %s\n", p.Name, count(p.Files, "file"))
				}
			}
			a.files("These cannot be copied", broken)
		})
		for _, pattern := range k.Unmatched() {
			a.notes([]string{fmt.Sprintf("the pattern %q in %s matches no file", pattern, kit.SpecName)})
		}
		return exitOK, err
	}
}

func shorten(text string, width int) string {
	if utf8.RuneCountInString(text) <= width {
		return text
	}
	return strings.TrimRight(string([]rune(text)[:width-3]), " ,.") + "..."
}

// table lines up columns. The given columns hold numbers and align right.
func (a *app) table(rows [][]string, numbers ...int) {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	for _, row := range rows {
		line := ""
		for i, cell := range row {
			space := strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell))
			if slices.Contains(numbers, i) {
				line += space + cell + "  "
			} else {
				line += cell + space + "  "
			}
		}
		a.printf("%s\n", strings.TrimRight(line, " "))
	}
}

func (a *app) why() func([]string) (int, error) {
	return func(args []string) (int, error) {
		if len(args) != 1 {
			return 0, usage("name one package")
		}
		p, err := a.open()
		if err != nil {
			return 0, err
		}
		links, err := p.Why(args[0])
		if err != nil {
			return 0, err
		}
		return exitOK, a.print(links, func() {
			for _, link := range links {
				if link.Kit != "" {
					a.printf("%s  (%s)\n", link.Package, link.Kit)
				} else {
					a.printf("%s\n", link.Package)
				}
			}
		})
	}
}

func (a *app) kit() func([]string) (int, error) {
	return func(args []string) (int, error) {
		if len(args) == 0 {
			return a.kits(false)
		}
		if len(args) != 2 {
			return 0, usage("give a name and a place")
		}
		registry, err := kit.UserRegistry()
		if err != nil {
			return 0, err
		}
		k, err := registry.Add(args[0], args[1])
		if err != nil {
			return 0, err
		}
		place, _ := registry.Place(k.Name)
		return exitOK, a.print(kitRow{Name: k.Name, Place: place}, func() {
			a.printf("%s is at %s. See its packages with: slipstock list %s\n", k.Name, place, k.Name)
		})
	}
}

func (a *app) adopt() func([]string) (int, error) {
	var options project.AdoptOptions
	a.flags.BoolVar(&options.DryRun, "n", false, "compare and write nothing")
	a.flags.StringVar(&options.Dir, "dir", "", "`FOLDER` of the copies, from the module's root")
	a.flags.StringVar(&options.Revision, "at", "", "the kit's `REVISION` that the copies were made from")
	return func(args []string) (int, error) {
		if len(args) != 1 || options.Dir == "" || options.Revision == "" {
			return 0, usage("give one kit, -dir and -at")
		}
		p, err := a.open()
		if err != nil {
			return 0, err
		}
		r, err := p.Adopt(args[0], options)
		if err != nil {
			return 0, err
		}
		a.notes(r.Notes)
		return exitOK, a.print(r, func() {
			a.printf("%s %s in %s\n", r.Kit, r.Version, r.Dir)
			a.printf("  %s from the kit: %d the same, %d edited here\n", count(r.Files, "file"), r.Same, len(r.Edited))
			if len(r.Edited) > 0 {
				a.printf("\nEdited here:\n")
				for _, e := range r.Edited {
					a.printf("  %s  +%d -%d\n", e.File, e.Added, e.Removed)
				}
			}
			a.files("Not from the kit", r.Added)
			a.files("In the kit and missing here. The next slipstock get or tidy adds them", r.Missing)
			if len(r.Loose) > 0 {
				a.printf("\n%s no copied package needs, such as %s. They stay, because a script may use them.\n", count(len(r.Loose), "file"), r.Loose[0])
				a.printf("Drop one with: slipstock get %s PATH@none\n", r.Kit)
			}
			if len(r.Unused) > 0 {
				a.printf("\n%s nothing here needs, such as %s. Remove them with: slipstock tidy\n", count(len(r.Unused), "package"), path.Clean(r.Unused[0]))
			}
			a.files("Nobody may take these from the kit", r.Problems)
			a.files("The kit does not offer these folders to public projects, and this project is public", r.Closed)
			next := "slipstock.lock is written."
			if r.DryRun {
				next = "Nothing was written."
			}
			if len(r.Edited)+len(r.Added) > 0 {
				next += " See the edits with: slipstock diff " + r.Kit + ". Send them to the kit with: slipstock back " + r.Kit
			}
			a.printf("\n%s\n", next)
		})
	}
}
