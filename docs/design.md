# Design: take the parts you use

**For a project:** use three packages from a kit of three hundred, build offline, publish the project, and reveal
nothing else about the kit. **For a kit:** decide what a public project may take, and get fixes back.

It replaces the copy scripts that projects otherwise write by hand, each with different rules.

## Why copies and not modules

A public project that requires a private module cannot be built by a stranger, `go install` ignores `vendor/`,
and `replace` breaks `go install` as well. Splitting a kit into many modules makes each one smaller but every one
must still be readable, and each needs its own versions. So a kit stays one module, and a project carries copies
of the packages it uses, inside its own module and under its own import path.

## Commands

They follow the Go commands people already know.

| Command | What it does |
|---|---|
| `slipstock get KIT[@REVISION] [PACKAGE...]` | Copy packages and everything of the kit they need. With no package, update the kit. With packages and no revision, a kit that is already here keeps its revision. `PACKAGE@none` drops one, and says why a package stays when something still needs it. |
| `slipstock tidy` | Make the copies match the project's imports: add what is imported and missing, remove what nothing uses. Commands, parts and single files that were asked for by name stay, because slipstock cannot see who uses them. |
| `slipstock verify` | Offline. Exit 1 when a copy was edited, is missing or was added by hand, or a public project would reveal something. `-allow-edits` accepts edits while they wait to go back, says how many it accepted, and never accepts conflict marks. |
| `slipstock diff [KIT]` | Local edits to copies, as a patch. `-update REVISION` shows what an update of KIT would change instead. |
| `slipstock back KIT` | The same edits as a patch for the kit, with its own import paths. `-apply` puts it in the kit's checkout. A file with conflict marks stops both. |
| `slipstock list [KIT]` | A kit's packages: purpose, what each brings along in packages, lines and outside modules, and what a listed package still needs listed. Internal packages and commands have no row. `-taken` shows what this project has instead. |
| `slipstock why PACKAGE` | The shortest chain of imports that brings a package or an outside module in. Offline. |
| `slipstock kit [NAME PATH-OR-URL]` | Record where a kit lives on this machine, or show the known ones. |
| `slipstock adopt KIT -dir DIR -at REVISION` | Take over copies that were made without slipstock. |
| `slipstock version` | The tag or commit of slipstock itself, as the Go command recorded it. |

Every command that writes to a project has `-n` to show the plan. `-o json` works everywhere.

## Files

**In the project, `slipstock.lock`** at the module root, JSON with sorted keys and one file per line. It is written
only by the commands. For each kit: its name, the exact revision and a readable version, the folder, the packages asked
for, and the hash of each copied file as the kit has it. `"public": true` applies the rules below, and `allow` lists exact texts that
`verify` lets through. It never holds a kit's location or module path.

**On the machine, where kits live:** `slipstock kit NAME PATH-OR-URL` records it in
`~/.config/slipstock/kits.json`. `SLIPSTOCK_KITS=name=path,...` overrides it. A path is a local checkout, read at a commit and never from its uncommitted files.
A URL is kept as a bare clone in the user's cache folder.

**In a kit, `slipstock.json`**, optional for private use. It is where the kit's owner stays in control:

| Key | Meaning |
|---|---|
| `name` | The kit's name. The last part of the module path by default. |
| `trim` | A leading folder dropped from copies, such as `lib/`. |
| `public` | Patterns of packages, files and parts (`part:NAME`) that a public project may take. **Without it a public project can take nothing.** |
| `never` | Patterns that nobody may take, such as licensed input. This wins over `public`. |
| `license` | `keep`, the default. `nearest`: a folder with a license file of its own is covered by that one alone. `project`: the owner allows copies to carry the license of the project that takes them. |
| `parts` | A name for files that are not a Go package: a pack of rules, stylesheets, CUE schemas. |

A field that slipstock does not know is an error, so a misspelled `never` cannot pass. The file on the kit's main branch decides about
`public` and `license` for every revision, because the owner may have changed their mind since, and a branch cannot open what main keeps
closed. Without a `main` or `master` branch, the main branch of the address it was cloned from decides, and then the commit that is checked out.
For a kit behind an address, a public project always gets the newest state first. `never` counts wherever it is written.

## Rules that must hold

1. **Only what is used.** The closure follows imports in every non-test Go file, for all platforms, plus embedded files, C and
   assembly files, the headers they include, and what cgo names below `${SRCDIR}`. Files with the build tag `ignore` are left out, as
   `go mod tidy` does. A kit with several modules is read as one tree, each import resolved by the longest module path. A single
   file that is not Go can be asked for by its path.
2. **One copy of each kit.** When a kit uses another known kit, whether through copies made by slipstock, a nested module in a vendor
   folder or a requirement, the project gets those packages from the original kit at the project's own revision, so types stay identical.
   Without one it takes the revision the kit used. A module that the project itself requires in `go.mod` stays a module.
3. **Reversible.** Only import paths change, and imports are sorted again when the original was formatted. Turning a copy back gives the
   kit's bytes exactly, and this is checked for each file while copying. A CUE file's import of its own kit is changed the same way.
   Test data and embedded files are never changed.
4. **Edits are never lost.** An update merges a local edit with the kit's change in three ways. When both changed the same lines, nothing
   at all is written and the files are named, until `-merge` asks for conflict marks. An edited copy is never removed, and a file that was
   added by hand is never overwritten. Until the marks are settled, `get` names the file, `verify` fails and `back` refuses.
5. **All or nothing.** The new and the old files are first written to `.slipstock-work` with a journal. Then files move into place one by
   one, with the lock last, and files that do not change are not touched. After a failure the command puts everything back. After a kill
   or a power cut the next command does, and `verify` reports it until then. Commands wait for each other. Links, paths outside the
   project and nested modules in the target are refused. So are a folder that already holds other files, file names that not every
   system has, two paths that differ only by upper and lower case, a copy of the kit's `go.mod`, and files that the kit keeps in git LFS.
6. **Outside modules are said, not added.** The result prints the exact `go get` for what the copies need, including a newer Go. A
   `replace` in a kit does not count, as in Go itself, and the result says so. Copies that use something only the replacement has do not
   build in the project.
7. **Layouts are kept.** The folder is `internal/<kit>` unless `-dir` says otherwise, so a project that already has copies in
   `internal/kit` or `third_party/toolkit` keeps its import paths. `slipstock adopt KIT -dir DIR -at REVISION` writes the lock for copies that
   exist, and shows how they differ from the kit. Each file keeps its form, with or without the first line and sorted imports. A copied
   file that no package needs stays wanted, because a script may use it.
8. **Tests on request.** `-tests` brings the tests whose imports are met, with their `testdata`, and lists the ones left behind. A test
   that uses a helper from a test file that stays behind stays behind too. When a test is missing a package that the
   project may take, the result prints the `get` that brings it.

## A public project

`slipstock get -public` or `"public": true` in the lock. No command turns it off again: somebody changes it to `false` by hand. Then:

- **Closed by default.** Only what the kit lists under `public` can be copied, including what a wanted package brings along. A refusal
  names the first chain of imports that leads there and everything to add to the kit's `slipstock.json`. License files always come along.
- `slipstock get` and `slipstock tidy` finish with what is now revealed: "toolkit: 14 of 212 packages, 3,100 of 96,000 lines", and name
  what this change added. The lines are Go without tests. `slipstock list -taken` shows it at any time.
- `verify` fails on a file in the copy folder that the lock does not name, so a whole kit cannot slip in by hand, not even with
  `-allow-edits`. It reports any
  home folder path, email address, or address of a private repository in the copies, and a `go.mod` that needs one. A repository counts as
  private when it has the name of a kit in the lock or the same owner as the project. It also reports private keys and access tokens
  of common shapes, and shows only how a token starts. `-allow TEXT` lets one exact text through, and `get`
  and `tidy` refuse to write copies that `verify` would report.
- **These are shapes, not a review.** Passwords, customer names, host names and other people's repositories have no shape that slipstock
  can tell from ordinary text. The output says so, and somebody has to read what a public project adds.
- The lock names the kit and its revision and nothing else, and nothing in the project needs access to the kit.
- Continuous integration can run the check without the kit and without installing slipstock: the `verify` package is
  standard library only, so a project can copy it in and call it from one test. It cannot know what
  a kit offers, so only commands that read the kit check that.

slipstock limits what is copied from now on. It cannot take back what a project's history already shows, and it says so when `adopt` or
`tidy` removes files from a public project.

**License.** A copy carries the kit's license file, because someone else's kit keeps its owner's terms. When the kit says
`"license": "project"`, the copies carry a short notice instead: they are used with the owner's permission and ship under the project's own
license. The permission lives in the kit, where only its owner can give it. License files deeper in the kit, which belong to other
people's code, always come along. A project without a license file gets the kit's. When the kit says `"license": "nearest"`, a package
in a folder with its own license brings that one and not the kit's.

## Each copied Go file starts with

`// Copied from toolkit. Return a fix with: slipstock back toolkit`

Copies that were adopted without that line stay without it. There is no revision in it, so an update changes only the files that changed.

## Packages

`slipstock` (commands), `kit` (reads a kit at a revision), `project` (the plan, the merge and the change on disk) and `verify` (the lock and
the check). `kit` and
`project` are usable from Go, so that a kit's own "new project" command can use them.

## Not doing

Copying part of a package, hosting a registry, languages other than Go beyond plain `parts`, and running any code from a kit.

## Status

There is no release yet. slipstock was tried on clones of real projects, both to copy into an empty project and to take
over copies that had been made by hand, and no project depends on it yet. Two limits showed up. Copies made by hand
often carry edits and files that the kit does not have, so `adopt` reports them instead of hiding them. A package that
needs a kit's replaced outside module does not build in the project, as rule 6 says.
