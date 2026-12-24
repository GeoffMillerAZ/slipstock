# Contributing

Bug reports, ideas and small fixes are welcome. Use an [issue form](https://github.com/GeoffMillerAZ/slipstock/issues/new/choose),
and report a security problem [in private](SECURITY.md). For anything larger than a fix, open an idea first, so
that you do not build something that is [out of scope](docs/intent/scope.md).

## Build and test

You need Git, the Go version in [go.mod](go.mod) or newer, and Bash. [Task](https://taskfile.dev) is a convenience.

```sh
task build    # or: go build -o bin/ ./...
task test     # or: go test ./...
task check    # everything a change must pass
```

The tests build real repositories and projects, so they take about a minute. To send a change, fork the repository,
make a branch and open a pull request against `main`.

[Lefthook](https://lefthook.dev) users can run `lefthook install` to check each commit and push. This is optional.
Pull requests run the same checks on Linux and macOS, and also look for data races, known vulnerabilities and secrets.

## What a good change looks like

- It does one thing, and a test fails without it. Tests build a real kit and a real project in a temporary folder.
- It adds no dependency. slipstock uses the standard library and `golang.org/x/mod`, and `verify` only the standard library.
- It updates [the design](docs/design.md) when behavior changes, and adds a line to [CHANGELOG.md](CHANGELOG.md) when a user would notice.
- It names no private project, folder or person. Kits and projects in tests and examples are invented.

[AGENTS.md](AGENTS.md) has the full rules. They are the same for people and for coding agents, and you answer for what your agent writes.

## Commits

Use a [conventional title](https://www.conventionalcommits.org) such as `fix: keep a local edit when an update fails`. Say why in
the body when it is not obvious, and end with a line that says what you checked:

```text
Verified: task check on macOS. Not tested on Linux.
```

Leave out links to assistant sessions and co-author lines for tools.

## License of your contribution

You contribute under the license of the folder you change, and keep your copyright: [Apache 2.0](verify/LICENSE) for
`verify`, and [FSL-1.1-ALv2](LICENSE.md) for everything else. Only send work that you have the right to license this
way. There is no contributor agreement to sign.

## How decisions are made

The maintainer, [@GeoffMillerAZ](https://github.com/GeoffMillerAZ), decides, in the open on the issue or pull request.
A choice that is costly to reverse or likely to come up again gets a short [decision record](docs/adr/README.md). Each record
says when to look at it again, and evidence that this has happened is the best way to reopen it.

## Releases

A release is a version tag and an entry in the changelog. There are no release builds and no release workflow, because
`go install` builds slipstock from the tag.
