# Roadmap

Engineering work that is known but not yet done. This file only points: each item names its source, which holds the detail and stays authoritative, gives the reason in one line and, where it applies, what triggers it. It carries no dates or estimates. An item is removed in the PR that completes it; a new item needs a source that already exists in the repository.

## Finish spec 01

- **Spec 01 to Implemented.** Update the Commands section of `AGENTS.md`, link the tests to the AC IDs and update the README status.
  Source: [spec 01](../specs/01-walking-skeleton.md), section 9.
  Why: the tasks become operational, and AGENTS.md still says they become operative with spec 01.
  Trigger: slice C merged.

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

- **Authentication and sessions.** The auth spike with the security review, and the WhatsApp device-matrix spike, come first; the ADR becomes Accepted only after the spike and the checklist pass. The other follow-ups stay in ADR-003.
  Source: [ADR-003](adr/003-authentication-and-sessions.md) (Status, Test strategy and Follow-ups); [ADR-002](adr/002-technology-stack.md), Follow-ups; [spec 01](../specs/01-walking-skeleton.md), section 10.
  Why: ADR-003 is Proposed (provisional), and it calls the device matrix a spike before the auth spec is Approved.
  Trigger: the auth spec.
- **Public database status in `Check`.** Decide whether the health check keeps showing the database status to unauthenticated callers.
  Source: [spec 01](../specs/01-walking-skeleton.md), section 3 ("Ping failure details") and section 4 ("Review fixes (2026-12-20)").
  Why: it was accepted for the skeleton and is marked to be revisited when authentication arrives.
  Trigger: the auth spec.
- **TanStack Router.** Add it at the version that the ADR-002 version policy gives at that time.
  Source: the slice B implementation decisions of [spec 01](../specs/01-walking-skeleton.md) (TanStack Router not added); [ADR-002](adr/002-technology-stack.md).
  Why: slice B has one page and uses TanStack Query only.
  Trigger: the first spec with more than one page.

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
- **Check that the explicit `default-days` holds back new releases.** Compare the age of each proposed version with the 3 days, and record the result in spec 01.
  Source: the cooldown Decision in section 4 of [spec 01](../specs/01-walking-skeleton.md).
  Why: it was set to test one hypothesis, and the cause of the early proposal is not known.
  Trigger: the next `npm` or `gomod` Dependabot PR.
- **Re-evaluate PostgreSQL and connect-go majors.**
  Source: [ADR-002](adr/002-technology-stack.md), version policy.
  Why: the policy kept PostgreSQL 18 and connect-go v1 because the newer majors were too recent.
  Trigger: PostgreSQL 19.1; for connect-go v2, when agents handle the v2 API reliably.

## Tooling

- **CI check linking AC IDs to tests.**
  Source: [spec 01](../specs/01-walking-skeleton.md), sections 7 (test names carry the AC ID) and 10.
  Why: today the link between an AC and its tests is a naming convention that nothing checks.
  Trigger: none set; out of scope for spec 01.
