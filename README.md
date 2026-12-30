# spec-driven-ai-architecture-lab

A public lab for agentic engineering: native, tool-agnostic Spec-Driven Development (SDD) applied to designing and building a production-grade web application, a family gift registry with secret claiming, with AI coding agents.

> **Status:** foundations in place. Workflow and governance ([ADR-001](docs/adr/001-native-sdd-vs-external-frameworks.md)), technology stack ([ADR-002](docs/adr/002-technology-stack.md)), authentication ([ADR-003](docs/adr/003-authentication-and-sessions.md)) and data model ([ADR-004](docs/adr/004-data-model-occasions-claims.md)) are accepted. Authentication ([spec 02](specs/02-auth.md)) is built: sign-in with Google or an emailed code, invitations, sessions, the family page and the operator commands; its manual verification on real devices is still pending. CI runs on every pull request and `main` is protected (PR-only, linear history). The walking skeleton ([spec 01](specs/01-walking-skeleton.md)) is implemented: a page that shows the health of the service and its database, through ConnectRPC and PostgreSQL, shipped as a container image. The first product, a family gift registry with secret claiming, comes next.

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
| `mise.toml` | Pinned toolchain, environment and tasks |
| `.claude/` | Permissions, sandbox settings, custom commands and skills |
| `.github/` | CI workflow (hygiene, lint, test, build) and Dependabot configuration |

## Author

Álvaro González Álvarez, software engineer and architect.
[LinkedIn](https://www.linkedin.com/in/alvarogonzalezalvarez/)

## License

[MIT](LICENSE)