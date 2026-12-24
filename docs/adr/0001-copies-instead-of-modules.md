# ADR-0001: Copy packages instead of requiring a module

- **Status:** Accepted
- **Date:** 2026-12-23

## Context

A project wants a few packages from a large private kit, and may be public itself. A stranger cannot build a public
project that requires a private module. `go install` ignores `vendor/`, and refuses a module whose `go.mod` has a `replace`.

## Decision

A kit stays one module. A project carries copies of the packages it uses, inside its own module and under its own
import path. A lock file records the revision and a hash of each file, so that copies can be checked, updated and sent back.

## Alternatives

- **Many small modules.** Each must still be readable by everyone who builds the project, and each needs its own versions.
- **`vendor/` or `replace`.** Both work in a checkout and fail with `go install`.
- **A copy script in each project.** It works, but every script has different rules and none returns fixes.

## Consequences

- A project builds offline and can be published without access to the kit.
- Fixes do not arrive by themselves. Somebody updates the copies in each project.
- Two projects that copy the same package have different types, so they cannot pass its values to each other in Go.

## Revisit when

Go lets a stranger build and install a public module whose requirements are private.
