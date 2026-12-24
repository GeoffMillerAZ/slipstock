# Scope

## In

- Copying whole Go packages of a kit, with what they import and embed, into a project's own module.
- Named parts of a kit that are not Go, such as stylesheets or schemas.
- Updating copies, merging local edits, and turning edits into a patch for the kit.
- An offline check that the copies are intact and that a public project shows only what it may.

## Out

- Copying part of a package.
- Hosting or searching a registry of kits.
- Languages other than Go, beyond plain parts.
- Running any code from a kit, including generators and hooks.
- Adding outside modules to a project. slipstock prints the command and the project's owner runs it.
- Removing something from a project's history.
- Legal advice. slipstock carries a license file or a notice and does not judge whether two licenses fit together.

## What people can rely on

There is no release yet, so anything can change. From the first release these change only with a note under "Breaking" in the
[changelog](../../CHANGELOG.md): command names and flags, exit codes, JSON output, `slipstock.lock`, `slipstock.json`,
and the exported names in `kit`, `project` and `verify`.
