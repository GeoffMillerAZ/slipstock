# ADR-0003: Use the Functional Source License, and Apache 2.0 for `verify`

- **Status:** Accepted
- **Date:** 2026-12-24

## Context

The maintainer wants people to use, change and share slipstock, also at work, and does not want somebody else to sell it as
a competing product. The package `verify` is different: projects copy it into their own code and run it in their own
checks, so its license has to fit into theirs.

## Decision

slipstock without `verify` is under [FSL-1.1-ALv2](../../LICENSE.md). Any use is allowed except a competing one, as the license defines it. Each version
also becomes available under Apache 2.0 two years after its release. We call slipstock "source available" and not "open
source", because the license is not approved by the Open Source Initiative.

The folder `verify` is under [Apache 2.0](../../verify/LICENSE), and each of its files says so. The kit file of this repository says
`"license": "nearest"`, so a copy of `verify` carries that license and no other. A contribution comes under the license
of the folder it changes.

Code that slipstock copies from a kit keeps the terms its owner chose. [The design](../design.md) says how a copy carries them.

## Alternatives

- **Apache 2.0.** Anyone could sell slipstock from the first day.
- **PolyForm Noncommercial.** It would also stop ordinary use at work.
- **Business Source License.** It restricts production use unless the maintainer grants it, and takes up to four years to open.

## Consequences

- Some companies and package lists accept only open source licenses and will leave slipstock out.
- GitHub shows the license as "Other", and pkg.go.dev does not show the documentation. `go doc` works.
- Anyone may sell a product that contains `verify`. It checks copies and makes none, so little is lost.
- `verify` may not import another package of slipstock. It uses only the standard library.

## Revisit when

The license stops a use the maintainer wants, or another package is copied into projects as often as `verify`.
