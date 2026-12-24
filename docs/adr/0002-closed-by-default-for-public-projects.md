# ADR-0002: A public project can take only what the kit lists

- **Status:** Accepted
- **Date:** 2026-12-23

## Context

One import can bring many others along. The person who runs `slipstock get` in a public project may not see
that, and what is published cannot be taken back.

## Decision

A public project can copy only packages and parts that match `public` in the kit's `slipstock.json`, including what a
wanted package brings along. Without that list it can take nothing. `never` wins over `public` and applies to every
project. The list lives in the kit, where its owner controls it. A refusal names the chain of imports and the line to add.

## Alternatives

- **Open, with a list of exceptions.** A new package would be exposed until somebody remembers to exclude it.
- **A warning.** It is read after the copy exists, or not at all.
- **A list in the project.** The person who wants the code would then give the permission.

## Consequences

- The first copy into a public project needs one change to the kit.
- A private project needs no setup, so its owner has to say `public` when it is published.
- slipstock cannot stop somebody who can read a kit from copying files by hand. `verify` finds files that the lock does not name.

## Revisit when

Owners routinely list everything, which would mean that the list protects nobody.
