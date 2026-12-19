# spec-driven-ai-architecture-lab

A public lab for agentic engineering: native, tool-agnostic Spec-Driven
Development (SDD) applied to designing and building a high-scalability web
system with AI coding agents.

> **Status:** bootstrap. The workflow and governance are defined; the project
> and technology stack are still to be selected (see [ADR-001](docs/adr/001-native-sdd-vs-external-frameworks.md);
> ADR-002 will cover the stack).

## What this repository is

A working lab, not a finished product. Everything is versioned in Git: agent
instructions, architecture decisions (ADRs) and specifications. The goal is to
show how architectural rigor is preserved when AI agents write most of the code.

## How it works

1. **Spec first:** every feature starts as a specification with numbered
   acceptance criteria, approved by a human before any production code.
2. **Plan, implement, verify:** agents plan, implement in small commits and run
   the compiler, linter and tests within a bounded retry loop.
3. **Decisions as code:** every structural decision is recorded as an ADR with
   alternatives, drivers and sources.
4. **Trunk-based Git:** short-lived branches, linear history, CI-gated `main`.

The full rules live in [`AGENTS.md`](AGENTS.md), the single source of truth for
any agent or contributor (`CLAUDE.md` imports it and adds Claude Code specifics).

## Repository map

| Path | Purpose |
|---|---|
| `AGENTS.md` | Governance and workflow rules for every agent |
| `CLAUDE.md` | Claude Code specifics on top of `AGENTS.md` |
| `docs/adr/` | Architecture Decision Records and template |
| `specs/` | Feature specifications (`<NN>-<feature>.md`) |
| `.claude/` | Permissions, sandbox settings, custom commands and skills |

## Author

Álvaro González Álvarez, software engineer and architect.
[LinkedIn](https://www.linkedin.com/in/alvarogonzalezalvarez/)

## License

[MIT](LICENSE)