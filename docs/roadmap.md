# Roadmap

Engineering work that is known but not yet done. This file only points: each item names its source, which holds the detail and stays authoritative, gives the reason in one line and, where it applies, what triggers it. It carries no dates or estimates. An item is removed in the PR that completes it; a new item needs a source that already exists in the repository.

## Zero-leakage, with the first claims spec

- **Keep claim descriptors out of the SPA bundle.** Exclude the claims and options packages from the TypeScript generation, or split the bundles, so that the SPA served to owners carries no claim descriptors.
  Source: the slice B implementation decisions of [spec 01](../specs/01-walking-skeleton.md) (the SPA bundle and the contract-option descriptors); [ADR-004](adr/004-data-model-occasions-claims.md), "Zero-leakage, layer by layer", points 1 and 2.
  Why: the bundle already carries the contract-option descriptors.
  Trigger: the first claim protos.
- **Contract guard rule, side-channel ACs and the metamorphic test.** Fill the rule function of the contract-guard harness, turn the side-channel catalogue into AC IDs, and add the executable invariant.
  Source: [ADR-004](adr/004-data-model-occasions-claims.md), "Zero-leakage, layer by layer", points 2, 4 and 5, and its Follow-ups; [spec 01](../specs/01-walking-skeleton.md), question 5 (contract guard) and section 10.
  Why: spec 01 scaffolds the guard with no rule, and the metamorphic test needs claims.
  Trigger: the first claims spec.

## Features

- **Authentication and sessions.** Implement [spec 02](../specs/02-auth.md), one slice at a time. The other follow-ups stay in ADR-003.
  Source: [spec 02](../specs/02-auth.md), section 6; [ADR-003](adr/003-authentication-and-sessions.md), Follow-ups.
  Why: slice F (administration) is not implemented.
  Trigger: slice F of spec 02.
- **Take the per-user lock in every writer of identities and addresses.**
  Source: `followAddress` in [`internal/auth/googlesignin.go`](../internal/auth/googlesignin.go) and `Sessions.change` in [`internal/auth/session.go`](../internal/auth/session.go).
  Why: both write a user's identities and addresses under that lock, and a writer without it can interleave.
  Trigger: slice F of spec 02.
- **A family switcher in the interface.** A member of several families sees the active one and cannot change it.
  Source: [spec 02](../specs/02-auth.md), the `SwitchFamily` RPC.
  Why: the server has it, and no acceptance criterion of the sign-in UI asks for a control.
  Trigger: the first page that depends on the active family.

## Deployment and operations

- **Deployment ADR.** Covers the deployment target, backups, observability and explicit container resource limits, with its own configuration instead of the development `compose.yaml`.
  Source: [ADR-002](adr/002-technology-stack.md), Follow-ups; [AGENTS.md](../AGENTS.md), Environment; the header of [`compose.yaml`](../compose.yaml).
  Why: the deployment target is undecided, and the development stack has no resource limits and uses development-only passwords.
  Trigger: before the first deployment.
- **MV-01: manual check of the image on the deployment hardware.**
  Source: [spec 01](../specs/01-walking-skeleton.md), section 8; [ADR-002](adr/002-technology-stack.md), Follow-ups; [AGENTS.md](../AGENTS.md), Environment.
  Why: it closes the ADR-002 follow-up on the target CPU and the distroless image; the result is recorded in the spec.
  Trigger: before the first deployment.
- **Close the "Revisit in slice B" note on the `Edit` ask rules.** Record the outcome in the spec: slice B fixed the layout (one `Dockerfile`, `compose.yaml` and `.dockerignore` at the root, each an exact `denyWrite` path), but no Decision records the revisit, and whether the `Edit` patterns match a nested path is still unverified.
  Source: [spec 01](../specs/01-walking-skeleton.md), section 4, question 8 (Known limits); [`.claude/settings.json`](../.claude/settings.json).
  Why: the note names slice B as the moment to revisit, and the spec says nothing since.
  Trigger: the next change to question 8.

## Dependency updates

- **`@connectrpc/connect` and `connect-web`, latest patch.** Bump both together in a separate `chore(deps)`.
  Source: the slice B implementation decisions of [spec 01](../specs/01-walking-skeleton.md) (web dependencies), which keep the version numbers.
  Why: both stay at the ADR-002 pin, and a newer patch exists.
  Trigger: any time, or the Dependabot `npm` PR that proposes the patch.
- **Lift the Dependabot `ignore` of `node` majors.** Remove it to take the upgrade, then restore it for the next major.
  Source: [`.github/dependabot.yml`](../.github/dependabot.yml), `docker`; [ADR-002](adr/002-technology-stack.md), version policy.
  Why: while it stands, no new Node major is proposed.
  Trigger: the next Node major is about three months old.
- **Lift the Dependabot `ignore` of `golang` feature releases.** Remove it to take the upgrade, then restore it for the next release.
  Source: [`.github/dependabot.yml`](../.github/dependabot.yml), `docker`; [ADR-002](adr/002-technology-stack.md), version policy.
  Why: while it stands, no new Go feature release is proposed; patches still are.
  Trigger: the next Go feature release is about three months old.
- **Lift the Dependabot `ignore` of `postgres` majors.** Remove it to take the upgrade, then restore it for the next major.
  Source: [`.github/dependabot.yml`](../.github/dependabot.yml), `docker-compose`; [ADR-002](adr/002-technology-stack.md), version policy.
  Why: while it stands, no new PostgreSQL major is proposed.
  Trigger: the PostgreSQL part of "Re-evaluate PostgreSQL and connect-go majors", below.
- **Lift the Dependabot `ignore` of `mock-oauth2-server` majors.** To take 7.x, in `compose.yaml` and the Go test together, narrow it so that 8.x stays excluded until it is old enough too, then restore it for the next major. Also check in the first Dependabot `docker-compose` run that it knows the image by the name the entry gives.
  Source: [`.github/dependabot.yml`](../.github/dependabot.yml), `docker-compose`; `mockImage` in [`internal/server/google_mock_integration_test.go`](../internal/server/google_mock_integration_test.go).
  Why: while it stands, no new major of the test provider is proposed; 7.x and 8.x were too recent for ADR-002's version policy on 2026-12-23.
  Trigger: 7.x is about three months old.
- **Check that the explicit `default-days` holds back new `gomod` releases.** Compare the age of each proposed module version with the 3 days, and record the result in spec 01.
  Source: the cooldown Decisions in section 4 of [spec 01](../specs/01-walking-skeleton.md).
  Why: it is verified for `npm` in the job logs; `gomod` is not yet observed.
  Trigger: the next `gomod` Dependabot PR.
- **Re-evaluate PostgreSQL and connect-go majors.**
  Source: [ADR-002](adr/002-technology-stack.md), version policy.
  Why: the policy kept PostgreSQL 18 and connect-go v1 because the newer majors were too recent.
  Trigger: PostgreSQL 19.1; for connect-go v2, when agents handle the v2 API reliably.

## Tooling

- **CI check linking AC IDs to tests.**
  Source: [spec 01](../specs/01-walking-skeleton.md), sections 7 (test names carry the AC ID) and 10.
  Why: today the link between an AC and its tests is a naming convention that nothing checks.
  Trigger: none set; out of scope for spec 01.
