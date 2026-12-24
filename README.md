# slipstock

Take the parts of a private Go kit that your project uses. They become part of your project, under your own import
path, so it builds offline and can be published without the rest of the kit. What is in a copied file is published
with it, so read what you publish. Fixes go back with one command.

There is no release yet, so anything can change. slipstock needs Git and Go 1.26.9 or newer, because older
versions have known flaws in the file functions that slipstock relies on to stay inside your project.

```sh
go install github.com/geoffmilleraz/slipstock@latest
```

```sh
slipstock kit toolkit ~/code/toolkit         # say once where the kit lives on this machine
slipstock list toolkit                       # its packages, and what each brings along
slipstock get toolkit table web/tableview    # copy two of them, with everything of the kit they need
slipstock verify                             # check the copies, offline
```

The copies are in `internal/toolkit`, and `slipstock.lock` records their revision and hashes. Commit both. `get` prints the
import paths, and the `go get` for outside modules that `go.mod` is missing.

## Day to day

| You want to | Run |
|---|---|
| move a kit to the commit that is checked out there | `slipstock get toolkit`, with `-n` to look first |
| match the copies to your imports | `slipstock tidy` |
| see what you edited in the copies | `slipstock diff` |
| send those edits to the kit | `slipstock back toolkit -apply`, commit there, then `slipstock get toolkit` |
| know why something is there | `slipstock why web/theme` |
| see how much of each kit you show | `slipstock list -taken` |
| take over copies made by hand | `slipstock adopt toolkit -dir third_party/toolkit -at REVISION` |

You can edit a copy. An update merges your edit with the kit's change. When both changed the same lines, nothing is
written until you ask for conflict marks with `-merge`. `slipstock help COMMAND` has more.

## A public project

Run `slipstock get -public` once. From then on the project can only take what the kit's owner lists as public, in a file
`slipstock.json` in the kit's root:

```json
{
  "name": "toolkit",
  "public": ["table", "web/*", "internal/pad"],
  "never": ["licensed"]
}
```

A pattern is a path from the kit's root. `*` stands for anything between two slashes, and a folder covers all it holds.
The list has to hold everything that a listed package imports, so here `table` needs `internal/pad`. `slipstock list` and
a refusal name what is missing. To make the project private again, change `"public": true` to `false` in `slipstock.lock`.

`verify` also fails when the copies hold one of these:

- a folder of somebody's machine or an email address,
- the address of a repository that has a kit's name or belongs to the owner of your project,
- a private key, or an access token of a common shape.

That is all it looks for. **It does not find passwords, customer names, host names or other people's repositories.**

To check this in continuous integration without installing slipstock, copy the check into your project:

```sh
slipstock kit slipstock https://github.com/geoffmilleraz/slipstock
slipstock get slipstock verify
```

`get` also asks you to raise the Go version in `go.mod` when it is older than the one slipstock declares. Then add a test
that imports `internal/slipstock/verify` from your module:

```go
func TestCopies(t *testing.T) {
	report, err := verify.Check(".")
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK() {
		t.Error(report)
	}
}
```

[How it works and why](docs/design.md). [How to contribute](CONTRIBUTING.md). [How to report a security problem](SECURITY.md).

## License

slipstock is source available, not open source, under [FSL-1.1-ALv2](LICENSE.md). Use it, change it and share it, also at
work. You may not sell it as a competing product. Each version becomes Apache 2.0 two years after its release.

The package `verify` is under [Apache 2.0](verify/LICENSE), so you can ship it inside your own checks, also in an open
source project. Code that you copy from a kit keeps the terms its owner chose.
