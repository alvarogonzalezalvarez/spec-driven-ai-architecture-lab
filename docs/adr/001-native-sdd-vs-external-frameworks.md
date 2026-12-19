# ADR-001: Adopting Native SDD over External Frameworks (OpenSpec / Spec Kit)

- **Status:** Accepted
- **Date:** 2026-12-18
- **Supersedes:** none

## Context
This project builds high-scalability web systems with AI agents while keeping architectural rigor. It needs a Spec-Driven Development (SDD) workflow that limits design drift across agent sessions, keeps decisions traceable in Git, and keeps the injected context lean. The team is a single architect working with agents, and the repository is also a public portfolio of the workflow itself.

## Decision Drivers
- **Ownership and learning:** designing and operating the workflow is part of the goal.
- **Solo author:** no need for cross-team coordination features.
- **Lean context:** control over exactly what is loaded into each agent session.
- **Traceability:** every structural decision and requirement versioned in Git.
- **Exit path:** specs remain plain Markdown with explicit acceptance criteria, making a future migration to OpenSpec or Spec-Kit feasible with limited rework.

## Alternatives Evaluated
### 1. External SDD frameworks (OpenSpec, Spec Kit)
- **Pros:** established conventions, ready-made commands and templates, recognizable to other engineers, structured change tracking.
- **Cons:** adds a layer of files, commands and conventions this project does not need for a single author; part of their value (multi-person workflows) does not apply; less control over the workflow I want to design and demonstrate.

### 2. Ad-hoc prompting ("vibe coding")
- **Pros:** no initial friction.
- **Cons:** architectural drift when context is compacted or sessions change, growing technical debt, no traceability of design decisions.

### 3. Lightweight native SDD (`AGENTS.md` + `docs/adr/` + `specs/` + Plan Mode)
- **Pros:** full control of the injected context, no external dependencies, direct use of Claude Code features (Plan Mode, subagents, commands, hooks, `/sandbox`), and plain-Markdown specs that can be mapped to OpenSpec's capability/change model with limited rework if we ever migrate.
- **Cons:** relies on discipline to write specs before code; risk of spec/code drift; conventions have to be designed and maintained by me.

## Decision
Adopt **lightweight native SDD** governed by `AGENTS.md` (imported by `CLAUDE.md`): structural decisions in `docs/adr/`, functional contracts in `specs/`, and no production code before an approved spec (exceptions defined in `AGENTS.md`). Revisit if the project gains multiple concurrent contributors or the native workflow becomes a maintenance burden.

## Consequences
- **Positive:** minimal tooling, a repository that acts as the single source of truth for any future AI or human contributor, and a workflow that is itself portfolio material.
- **Negative / trade-offs:** discipline and maintenance are on me; spec/code drift must be mitigated (acceptance-criteria IDs referenced by tests, checked in CI).
- **Follow-ups:**
  - ADR-002 will document the technology stack selection.
  - Optional time-boxed spike comparing the native workflow with OpenSpec on the same small feature (effort, context size, result quality) to back this decision with data.

## References
- OpenSpec and Spec Kit repositories and documentation (access date: 2026-12-18).