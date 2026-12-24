# AGENTS.md — spec-driven-ai-architecture-lab

## Project
Portfolio lab for agentic engineering: native, tool-agnostic Spec-Driven Development.
Stack: Go + ConnectRPC/Protobuf (Buf) + sqlc/pgx + PostgreSQL + React SPA (TanStack Router/Query, Vite, TypeScript); decisions in `docs/adr/002-technology-stack.md`, pinned versions in `mise.toml`. Runs locally (WSL2, containers); final deployment target is undecided, so keep everything containerized and 12-factor.

## Domain invariants
- Zero-leakage: the owner of a wish list must never see claim data or side channels on their own list (ordering, timestamps, payload size, edit locks, counters, notifications, realtime, errors, AI/MCP). See `docs/adr/004-data-model-occasions-claims.md`.
- Any change to owner-facing RPCs, queries or streams must keep the metamorphic zero-leakage test green; never weaken it to get green.

## Language
- Repo artifacts (code, docs, specs, ADRs, commits): English.
- User-facing text of the app (interface and emails): Spanish and English (spec 02).
- Replies to the user in chat: Spanish.

## Environment
Stable facts about where this project is built and run that are not recorded elsewhere in the repo. They are the ground truth for reviews: a doc that contradicts them is a finding. Deployment targets and ingress are in ADR-002. Update this section when the environment changes.
- Development: Windows 11 + WSL2 (Ubuntu), repository in the WSL filesystem, Docker Engine inside WSL (not Docker Desktop), x86-64, 32 GB RAM. Author's time zone: Europe/Madrid.
- Shared NAS: if deployed on the Synology DS920+, the app shares it with a live site and a MongoDB instance that must keep running, so containers there need explicit resource limits.
- Domains: the author owns `alvarogonzalezalvarez.com` (planned host of this app, on a subdomain) and `mansionderceto.com`.
- Source and CI: GitHub, `gh` over HTTPS, GitHub Actions. `main` is protected by a ruleset (PR-only, linear history, required status checks).

## Workflow
1. Spec: create/update `specs/<NN>-<feature>.md` (Status: Draft) and get explicit approval before writing production code. Only the user sets a spec to Approved. No spec needed for: bug fixes restoring documented behavior, behavior-preserving refactors, tooling/config, and throwaway spikes on `spike/*` branches.
2. Plan: plan before implementing; use the tool's planning mode if available for non-trivial work.
3. Implement in small commits (Conventional Commits).
4. Verify: run compiler, linter and tests until all pass, within the retry limit in Guardrails.
5. Set the spec to Implemented; link tests to acceptance-criteria IDs.

## Git Strategy
- Model: Trunk-Based Development. `main` must always remain green and deployable.
- Branching:
  - Never commit implementation code directly to `main`; use a short-lived branch per spec or change (`feat/<NN>-<slug>`, `fix/<slug>`, `docs/<slug>`, `chore/<slug>`), merged within 1-2 days. Rebase on `main` often; split large specs into independently mergeable slices (use feature flags for unfinished behavior).
  - The branch prefix matches the Conventional Commit type. `docs/` is for specs, ADRs and prose documentation; `chore/` is for tooling, CI, configuration and agent setup with no product behaviour change. A branch that mixes both uses the prefix of its main purpose; split it only when the parts are independent.
  - Use `spike/<slug>` for throwaway experiments (never merged).
  - Dependabot's own `dependabot/…` branches are an exception to these prefixes.
  - Parallel agent sessions use `git worktree` in `../<repo>-wt/<slug>`.
  - Governance docs (`AGENTS.md`, `CLAUDE.md` and the initial ADRs ADR-002 to 004) may go straight to `main` during bootstrap only. Bootstrap ends when the first CI workflow is merged; from then on, never push to `main` directly and merge via PR.
- Merging: rebase and fast-forward only; keep history linear.
- Commits: Atomic Conventional Commits (`feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`) in English. Reference spec/ADR IDs in the body when relevant.
- Safety:
  - Never run `git push --force`, `git reset --hard`, `git clean -fd`, `git branch -D` or rewrite published history without explicit approval.
  - Never bypass hooks (`--no-verify`). Review `git status` and `git diff` before each commit; stage files explicitly.
  - Pushing own feature branches is allowed; ask before opening PRs. Pushing to main is only allowed during bootstrap.

## Specs
File: `specs/<NN>-<feature>.md`. Header: Status (Draft | Approved | Implemented), Capability (domain tag, e.g. `auth`), Amends (spec numbers, if any) and related ADRs.
Sections: Objective, Interface Contracts, Execution Flow & Edge Cases, Acceptance Criteria (numbered AC-01..., written as Given/When/Then scenarios) / Test Plan.
A spec describes the current intended behavior of its feature. A behavior change to an Implemented feature updates the same spec in the same PR as the code (Git history is the delta). For large or cross-cutting changes, create a new spec listing the old one under `Amends`.

## ADRs
Every structural decision (stack, data, messaging, concurrency, significant dependency such as a framework, datastore or SDK) needs an ADR before implementation, created from `docs/adr/000-adr-template.md` as `docs/adr/<NNN>-<slug>.md`. Never edit an Accepted ADR's decision; supersede it with a new one. Minor libraries only need a one-line justification in the commit body.

## Guardrails
- Verification loop: at most 5 attempts per failing check, then stop and report. Never weaken, skip or delete tests, lint rules or acceptance criteria to get green; ask first.
- Ask before adding significant dependencies (see ADRs), changing architecture, or touching CI/infra.
- Never read or commit secrets (.env*, keys, credentials). Never touch credential stores such as ~/.ssh, ~/.aws or ~/.config/gh.
- Do not directly edit, create, or delete files outside the repository root or its git worktrees (implicit writes by package managers and build tools to standard caches under ~ are allowed). Reading outside the repo (dependency sources, tool caches) is allowed when needed; ask before reading anything else under ~.
- Prefer static typing and explicit error handling where the stack allows; keep dependencies minimal and justified.

## Commands
Toolchain pinned in `mise.toml`.
- Setup: `mise install` (run by the author in a normal terminal)
- Web dependencies: `mise run web:install` (run by the author), needed before `gen`, `lint`, `test:unit` and `build`, and again after a lockfile change
- Never edit generated code (Protobuf/Connect stubs, sqlc output); change the source (`.proto`, SQL) and regenerate with `mise run gen`.
- Codegen (Buf + sqlc): `mise run gen`
- Lint: `mise run lint`
- Test (Go + Vitest): `mise run test`, or each half: `mise run test:unit` (no Docker) and `mise run test:integration`
- Build: `mise run build`
- Production image: `mise run build:image`
- Run locally: `mise run dev`
- End-to-end (Playwright): `mise run e2e`; needs `mise run web:install` and `mise run e2e:install` (the browser, run by the author) first
- Docker: the tasks that need it (`test`, `test:integration`, `build:image`, `dev`, `e2e`) need the author's approval, or the author runs them (spec 01, question 8).