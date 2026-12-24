# Security

## Report a problem

Use [private vulnerability reporting](https://github.com/GeoffMillerAZ/slipstock/security/advisories/new) on GitHub.
Do not open an issue or a pull request, and do not include real private code. Say what you ran, what happened and what you
expected. One person maintains slipstock, so expect a first answer within about a week. There is no bounty.

## What counts

- slipstock copies something a kit's owner kept back: a package or part matched by `never`, or one that a public
  project takes although `public` does not list it.
- slipstock writes outside the project, or into a kit's checkout without `slipstock back -apply`.
- slipstock or `verify` runs code from a kit, for example through a crafted file, name, link or Git setting.

## What is an ordinary bug

- `slipstock verify` misses an address, a folder, a key or a token in a copy. It looks for known shapes and cannot promise
  to find everything. It does not look for passwords, names or host names.
- Something private was already in a project's history. slipstock cannot take it back.
- A dependency has a known problem that slipstock does not reach.

## Supported versions

Only the newest release gets fixes. Before the first release, that is the `main` branch.
