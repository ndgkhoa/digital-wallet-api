# 0003. Wire dependencies by hand in one composition root

- Status: accepted
- Date: 2026-12-18

## Context
Services need a database, a clock, policies and adapters. The wiring must be easy to read and to change, and tests must be able to replace outside systems.

## Options
| Option | For | Against |
|---|---|---|
| Globals and `init()` | Little code | Hidden state; tests interfere with each other |
| DI container (wire, fx) | Less wiring code at large scale | Magic and generated or reflective wiring for a graph that fits in one file |
| Constructors with a `Deps` struct, called from `internal/app` | Plain Go; the graph is visible in one place | Some repetitive code |

## Decision
Every component has a constructor that takes its required dependencies and fails if one is missing. Only `internal/app` calls constructors of several packages.

## Consequences
- No package-level mutable state outside generated code.
- Adding a dependency means editing `internal/app`, which reviewers see.
