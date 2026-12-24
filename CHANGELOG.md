# Changelog

This file follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and releases follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

The first release will hold everything below. [The design](docs/design.md) says how each part behaves.

### Added

- `slipstock get` copies packages of a kit, with everything of the kit they import and embed, under the project's own import
  path. It updates a kit, merges local edits and drops packages. `-n` shows the plan and `-tests` brings tests along.
- `slipstock tidy` makes the copies match the project's imports and never removes an edit.
- `slipstock verify` checks the copies offline. The `verify` package does the same from a project's own test.
- A file with conflict marks fails `verify`, also with `-allow-edits`, and `slipstock back` refuses it.
- `slipstock diff` shows local edits as a patch, and what an update would change. `slipstock back` turns edits into a patch for
  the kit, and `-apply` puts it in the kit's checkout.
- `slipstock list`, `slipstock why`, `slipstock kit`, `slipstock adopt` and `slipstock version`.
- `slipstock.lock` in the project, with the revision and a hash of each copied file, and `slipstock.json` in the kit.
- Rules for public projects: only what the kit's owner lists under `public` can be copied, `never` applies to
  everyone, and `verify` reports folders of somebody's machine, email addresses, addresses of private repositories,
  private keys and access tokens of common shapes. It does not find passwords, names or host names.
- The kit's owner decides which license a copy carries: the kit's, the nearest one to the package, or the project's own.
- The package `verify` is under Apache 2.0. Everything else is under FSL-1.1-ALv2.
- Changes are all or nothing: a command that fails or is stopped leaves the project as it was.
- Every command takes `-o json`, and exits 0 when it worked, 1 when it found a problem and 2 when it could not run.

[Unreleased]: https://github.com/GeoffMillerAZ/slipstock/commits/main
