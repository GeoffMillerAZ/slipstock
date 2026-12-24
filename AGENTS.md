# slipstock agent guidance

slipstock copies the parts of a private Go kit that a project uses into that project, keeps them current and
sends fixes back. Read [the design](docs/design.md) before changing behavior. It is one page.

This is the only instruction file. Do not add a `CLAUDE.md`, because some agents would then stop reading this one.

## Rules

- Write plain sentences everywhere: comments, documents, commit messages and output.
- Standard library and `golang.org/x/mod` only. `verify` is standard library only, because projects copy it.
- Commands put answers on stdout and notes on stderr, take `-o json`, and exit 0 when they worked, 1 when they
  found a problem and 2 when they could not run or were called wrongly.
- This repository is public. Never name a private project, folder or address in code, tests, documents or commit messages.
  Use invented kits such as `toolkit`, `example.com` and `/home/you`. A test that needs a text the privacy check
  refuses joins it from two pieces.
- Prove behavior with tests that build a real kit and a real project in a temporary folder. Keep Go scratch files
  outside every module.
- Never write into a kit's checkout, except when `slipstock back -apply` is asked to.
- Commits: conventional title, one reviewable change, an honest `Verified:` line, no co-author line and no session link.

## Commands

| Command | What it does |
|---|---|
| `task check` | Formatting, privacy, `go mod tidy`, `go vet` and the tests. Run it before merging. |
| `task test -- -run Name` | The tests, with any `go test` flags. |
| `task build` | Builds the command into `bin/`. |
| `scripts/privacy-check.sh` | Looks for home folders, email addresses and session links in files and unpublished commits. |

Without [Task](https://taskfile.dev), run the lines in [Taskfile.yml](Taskfile.yml) by hand.

## Layout

| Path | What it holds |
|---|---|
| `main.go`, `commands.go` | The command line: flags, help, output and exit codes. |
| `kit/` | Reads a kit at a revision and follows its imports. |
| `project/` | The plan, the merge and the swap that writes all of it or nothing. |
| `verify/` | The lock's format and the offline check. Projects can copy it. |
| `internal/git/`, `internal/repotest/` | How slipstock runs Git, and helpers that build kits and projects for tests. |
| `slipstock.json` | What a public project may copy from this repository. |
| `scripts/`, `.github/` | The formatting and privacy checks, and continuous integration. |
| `docs/design.md` | How slipstock behaves. It changes in the same commit as the behavior. |
| `docs/intent/`, `docs/adr/` | Why it is this way, and what was decided. |

## Intent

Before changing a command, a file format or a rule about what may be copied, read the
[intent router](docs/intent/README.md) and the page it names. Honor the [invariants](docs/intent/invariants.md)
and accepted [decisions](docs/adr/README.md). When a change conflicts with one, or a "Revisit when" has come true, say so
before you write code. [Autonomy](docs/intent/autonomy.md) says what needs the maintainer.
