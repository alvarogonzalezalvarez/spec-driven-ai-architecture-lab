# ADR-002: Technology Stack — Go + ConnectRPC + sqlc + PostgreSQL + React SPA

- **Status:** Accepted
- **Date:** 2026-12-19
- **Supersedes:** none

## Context
The first product built with the native SDD workflow ([ADR-001](001-native-sdd-vs-external-frameworks.md)) is a family gift registry with secret claiming: members maintain their own wish lists, other members browse those lists and claim gifts so nobody buys duplicates. It starts with the Christmas / Three Kings' Day season and will later be reused for birthdays, name days and other occasions.

Constraints and requirements that shape the stack:
- **Zero-leakage invariant (core domain rule):** a list owner must never see claim status, claimant identity or any side channel on their own list. Side channels include item ordering, timestamps, payload size, locked edit states, counters, notifications, realtime updates, error messages and AI/MCP interfaces. On everyone else's lists, the same user sees who claimed what. Modeled in [ADR-004](004-data-model-occasions-claims.md).
- **Atomic claiming:** two relatives can never claim the same gift.
- **Mobile-first;** relatives arrive from WhatsApp links. Google Sign-In (OIDC) is the primary login, with a fallback for relatives without Google ([ADR-003](003-authentication-and-sessions.md)).
- **Runtime environments:** local development in containers on Windows 11 + WSL2; 12-factor. Deployment candidates are a Synology DS920+ (Intel Celeron J4125; Intel ARK lists SSE4.2 and no AVX; 20 GB RAM shared with a live site and a MongoDB instance) or a cheap VPS/PaaS. A public HTTPS URL is needed early for OIDC testing on phones.
- **Context:** learning and portfolio project with a production-grade bar; AI agents write most of the code under the SDD loop (spec → plan → small commits → compiler/lint/tests, max 5 retries). No hard delivery date: depth is preferred over time-to-first-feature.

## Decision Drivers
- **AI-friendliness:**
  - end-to-end type safety that structurally prevents leaks in API DTOs;
  - fast compile/test feedback for the agent loop;
  - high LLM code-generation accuracy, including APIs that predate model training cutoffs.
- **Operational simplicity:** containerized dev on WSL2; a small, CPU-baseline image with a modest memory footprint that runs on the J4125 (shared with other workloads) and on any VPS.
- **Data integrity and concurrency:** transactional claiming; clean modeling of the zero-leakage rule.
- **Learning value:** modern tooling outside the author's Java/Spring/Node comfort zone that still builds on an architecture background.

## Alternatives Evaluated
Versions were checked on 2026-12-19 in the official registries; see References.

### 1. TS-Start — TanStack Start 1.x, React 19.3, Vite 8, Node 26 LTS, Drizzle or Kysely, Better Auth, PostgreSQL
- **Pros:**
  - Single language and type system; server functions infer types end to end with no codegen.
  - SSR gives fast first paint and Open Graph tags for free.
  - Better Auth ships Google login, email OTP and organizations/invitations out of the box.
  - TypeScript 7 (native compiler) makes type-checking fast, and LLM accuracy for TS/React is very high.
  - Fastest time to first feature.
- **Cons:**
  - Types are structural. An object wider than its declared DTO type compiles and is serialized whole, so leak safety depends on a discipline rather than the compiler: a mandatory output-schema wrapper (e.g. a Zod object, which strips unknown keys) on every server function.
  - Anything a loader returns reaches the browser, including the SSR hydration payload.
  - TanStack Start 1.0 shipped on 2026-10-13 and renamed RC APIs (`.inputValidator()` became `.validator()`), so LLMs drift towards the RC API.
  - Drizzle 1.0 is still a release candidate.
  - The production runtime carries the npm dependency tree.

### 2. Kotlin-Spring — Java 25 LTS, Kotlin 2.5, Spring Boot 4.2, Spring Modulith, jOOQ, Flyway, Spring Security OAuth2 login, React SPA with an OpenAPI-generated client
- **Pros:**
  - DTOs are nominal: Jackson serializes only declared properties.
  - jOOQ gives best-in-class typed SQL.
  - Modulith adds verifiable module boundaries.
  - Spring Security's OIDC client and one-time-token login are battle-tested.
  - Leverages 15 years of author expertise.
- **Cons:**
  - Lowest learning value.
  - Slowest feedback loop (Gradle, Kotlin compile, Spring context tests).
  - Highest memory footprint on a NAS whose RAM is shared with a live site and MongoDB.
  - The OpenAPI codegen hop between two languages.
  - Boot 4 / Jackson 3 changes are newer than much LLM training data.

### 3. Go-Connect — Go 1.27, ConnectRPC + Protobuf (Buf), sqlc + pgx, PostgreSQL, React 19.3 SPA (TanStack Router/Query) embedded in the Go binary
- **Pros:**
  - **Leak-resistant boundaries:** a schema-first contract with one protobuf message per audience. `OwnerWishlistView` has no claim fields, and protobuf serializes only declared fields. Being a SPA, there is no SSR hydration blob.
  - **Contract as an SDD artifact:** `buf lint` and `buf breaking` run in CI, and the TypeScript client is generated from the same schema (protobuf-es + connect-query for TanStack Query).
  - **SQL-first data access:** sqlc checks queries at compile time, and the owner query simply never joins claims.
  - **Fast agent loop:** Go compiles and tests very fast.
  - **Small runtime:** a static binary built with `GOAMD64=v1` by default runs on CPUs without AVX. It fits a distroless image with tens of MB of RAM, and the production runtime has no npm dependencies.
  - **Learning value:** a new language plus schema-first API governance.
- **Cons:**
  - Two languages and a codegen step.
  - Authentication has to be built (or delegated to an IdP; see ADR-003).
  - proto3 quirks: field presence, zero values, and int64 encoded as a JSON string.
  - Realtime (server streams/SSE) and server-injected Open Graph tags for WhatsApp previews must be built.
  - Protobuf keeps unknown fields when it decodes a richer message, and Connect can serve side-effect-free RPCs as cacheable GETs. Both are leak vectors handled in ADR-004.
  - connect-go v2 (December 2026) is newer than LLM training data.

### Pruned before scoring
- **Elixir / Phoenix LiveView (runner-up):**
  - Strongest zero-leakage by architecture: there is no client data API, and data that is not rendered never leaves the server.
  - Native realtime (PubSub), scoped auth generators, and an AGENTS.md generated by `phx.new`.
  - Pruned for weaker static contracts (gradual typing only, no type signatures yet in 1.20) and LLM drift on LiveView idioms.
- **Rust (Axum/Leptos):** slowest feedback loop and Leptos API churn; overkill for this domain.
- **Next.js:**
  - The React Server Components / Flight attack surface: CVE-2025-55182 "React2Shell", CVSS 10.
  - The same loader-to-browser leak exposure as option 1.
- **Bun as runtime:** default x64 builds need AVX2 and the "baseline" builds have had SIGILL regressions on CPUs without AVX, which is a risk on the J4125.

### Comparison (1 = weak, 5 = strong)
| Criterion | TS-Start | Kotlin-Spring | Go-Connect |
|---|---|---|---|
| Type safety vs DTO leaks | 3 | 4 | 4 |
| Compile/test loop speed | 4 | 2 | 5 |
| LLM accuracy | 4 | 4 | 4 |
| Operations (WSL2 / NAS / VPS) | 4 | 3 | 5 |
| Transactional claiming | 4 | 5 | 5 |
| Side-channel modeling | 3 | 4 | 4 |
| Learning value | 3 | 2 | 4 |
| Time to first feature (not a driver) | 5 | 4 | 3 |

An independent fresh-context review ranked the options **Go-Connect ≈ LiveView > TS-Start > Kotlin-Spring**. It agreed with the winner on conditions, which are adopted below, and pointed out that the leak advantage over TS-Start is real but smaller than first scored.

## Decision
Adopt **Go-Connect**:
- **Backend:** a single Go modular monolith.
  - API: ConnectRPC with a schema-first Protobuf contract managed by Buf.
  - Data: PostgreSQL through pgx with sqlc-generated queries and goose migrations.
- **Frontend:** a React SPA (TanStack Router + Query, Vite, TypeScript), built at image-build time and embedded in the binary.
- **Deployment unit:** one app container plus PostgreSQL.

| Component | Version pinned | Released |
|---|---|---|
| Go | 1.27.5 | 2026-12-08 (1.27 GA 2026-08-19) |
| connect-go | v1.21.x (v1.21.1) | 2026-10-14 |
| Buf CLI | 1.76.0 | 2026-12-03 |
| protobuf-es / connect-web / connect-query | 2.17.0 / 2.4.1 / 2.3.1 | 2026-11-05 / 2026-12-11 / 2026-08-09 |
| sqlc | 1.31.1 | 2026-04-22 |
| pgx | v5.13.0 | 2026-11-11 |
| goose | v3.30.2 | 2026-11-25 |
| PostgreSQL | 18.7 | 2026-11-09 (18 GA 2025-09-25) |
| golangci-lint | v2.16.0 | 2026-12-09 |
| testcontainers-go | v0.45.0 | 2026-11-05 |
| Node.js (build only) | 26.15.1 LTS | 2026-12-17 |
| pnpm | 12.30.1 | 2026-12-17 |
| TypeScript | 7.1.2 | 2026-12-17 (7.0 native compiler 2026-07-08) |
| React | 19.3.1 | 2026-10-14 |
| Vite | 8.4.4 | 2026-12-15 (8.0 GA 2026-03-12) |
| TanStack Router / Query | 1.171.0 / 5.108.9 | 2026-12-05 / 2026-12-18 |
| Vitest / Playwright | 5.1.2 / 1.66.1 | 2026-11-25 / 2026-12-17 |

**Version policy:**
- Use the latest stable release by default.
- When the newest major is less than about three months old, use the previous mature line. Hence PostgreSQL 18.7 instead of 19.0 (GA 2026-11-19), and connect-go v1.21.x instead of v2.2.0 (2026-12-09).
- Re-evaluate at PostgreSQL 19.1+. Migrate connect-go with the official `connect-go-v2-migrate` tool once agents handle the v2 API reliably.
- Exact patch versions are pinned in `mise.toml`, `go.mod` and the lockfiles.

**Ingress:**
- A subdomain of `alvarogonzalezalvarez.com` through **Cloudflare Tunnel**: a stable HTTPS URL for OIDC redirect URIs with no open ports, usable from WSL2 or the NAS.
- Trade-off accepted: Cloudflare terminates TLS. The threat model is family members, not the CDN.

**Conditions:**
1. Pin connect-go v1.
2. A lint rule or Buf custom option that forbids claim types, including nested ones, in owner-audience messages.
3. A byte-identical metamorphic test of owner responses (ADR-004).
4. Authentication is time-boxed: a 1-day spike plus a security review (ADR-003).

**What would change this decision:**
- A hard MVP deadline: switch to TS-Start.
- Realtime claim sync becoming a must-have: switch to Phoenix LiveView.
- The auth spike failing review: keep the stack and switch [ADR-003](003-authentication-and-sessions.md) to its option 2 (self-hosted IdP container).
- Agent accuracy on ConnectRPC/protobuf-es being consistently poor: keep Go and move the contract to OpenAPI-first.

## Consequences
- **Positive:**
  - Leak-resistant typed boundaries.
  - A contract that is itself versioned and checked in CI.
  - A tiny, portable runtime image.
  - Fast verification loops for agents.
  - Deep learning value.
- **Negative / trade-offs:**
  - Two toolchains (Go and Node for the frontend build) and a codegen step.
  - More security-critical code owned in-house.
  - Realtime and Open Graph tags must be built.
  - The first feature arrives later than with the alternatives.
- **Follow-ups:**
  - [ADR-003](003-authentication-and-sessions.md) authentication and sessions; [ADR-004](004-data-model-occasions-claims.md) data model for occasions and claims.
  - `specs/01-walking-skeleton.md`: repo layout, `mise` tasks, Docker Compose, CI.
  - Spike: Google sign-in from WhatsApp links on real Android and iOS devices, with WhatsApp's in-app browser on and off.
  - Check: `grep -c avx /proc/cpuinfo` on the DS920+, and run the distroless image there.
  - Future ADRs: deployment target (NAS vs VPS), backups, observability.
  - Container resource limits (memory/CPU) on the NAS, so the app and PostgreSQL cannot starve the live site and MongoDB; decided in the future deployment ADR.

## References
All accessed 2026-12-19.

**Versions and release status:**
- Registries: registry.npmjs.org, proxy.golang.org, repo1.maven.org, hex.pm, endoflife.date (postgresql, nodejs, go, spring-boot, kotlin, eclipse-temurin, elixir, bun).
- Go 1.27 release notes: https://go.dev/doc/go1.27
- Go minimum requirements (GOAMD64): https://go.dev/wiki/MinimumRequirements
- connect-go releases: https://github.com/connectrpc/connect-go/releases
- PostgreSQL 19 release: https://www.postgresql.org/about/news/postgresql-19-released-3449/
- Node.js releases: https://nodejs.org/en/about/releases/
- TypeScript 7.0: https://devblogs.microsoft.com/typescript/announcing-typescript-7-0/
- Vite 8: https://vite.dev/blog/announcing-vite8
- TanStack Start 1.0: https://tanstack.com/blog/tanstack-start-1-0
- Elixir 1.20: https://elixir-lang.org/blog/2026/06/03/elixir-v1-20-0-released
- Drizzle releases: https://orm.drizzle.team/docs/latest-releases

**Deployment hardware and runtimes:**
- Intel Celeron J4125 specifications: https://www.intel.com/content/www/us/en/products/sku/197305/intel-celeron-processor-j4125-4m-cache-up-to-2-70-ghz/specifications.html
- Bun on CPUs without AVX: https://github.com/oven-sh/bun/issues/18009

**Security:**
- React2Shell advisory: https://react.dev/blog/2025/12/03/critical-security-vulnerability-in-react-server-components

**Languages for agentic coding:**
- Agentic coding with Go (Ronacher): https://lucumr.pocoo.org/2025/6/12/agentic-coding/
- Go for AI-assisted engineering (Google): https://developers.googleblog.com/en/why-go-is-an-ideal-language-for-ai-assisted-software-engineering/
- AutoCodeBench: https://arxiv.org/abs/2508.09101

**Ingress:**
- Cloudflare Tunnel documentation: https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/
