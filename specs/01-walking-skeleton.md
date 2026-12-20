# Spec 01: Walking Skeleton

- **Status:** Approved
- **Capability:** `platform`
- **Amends:** none
- **Related ADRs:** [ADR-002](../docs/adr/002-technology-stack.md) (stack), [ADR-004](../docs/adr/004-data-model-occasions-claims.md) (zero-leakage contract guard). [ADR-003](../docs/adr/003-authentication-and-sessions.md) is out of scope here (no authentication in the skeleton).

## 1. Objective
The thinnest end-to-end slice of the product: a Protobuf contract, a Go ConnectRPC handler, PostgreSQL, a generated TypeScript client and a React SPA embedded in a distroless binary. It is driven by operational `mise` tasks, runs locally with Docker Compose, and is gated by CI.

It contains no domain features and no authentication. Its purpose is to fix the repository layout, the codegen pipeline, the verification loop and the delivery pipeline, so that later specs only add behavior.

Delivery is split into three independently mergeable slices (see [section 6](#6-prerequisite-slices-and-merge-order)) after one prerequisite policy PR.

## 2. Interface Contracts

### Protobuf
- `proto/giftlist/health/v1/health.proto`, package `giftlist.health.v1`:
  - `HealthService.Check(CheckRequest) returns (CheckResponse)`.
  - `CheckResponse { ServingStatus status = 1; ServingStatus database = 2; }`.
  - `enum ServingStatus { SERVING_STATUS_UNSPECIFIED = 0; SERVING_STATUS_SERVING = 1; SERVING_STATUS_NOT_SERVING = 2; }`.
  - The RPC is a plain POST: no `NO_SIDE_EFFECTS` and no GET, so it is never cacheable (ADR-004).
  - A custom proto is used instead of `grpc.health.v1` so that the skeleton exercises the Go and TypeScript codegen for our own package.
- `proto/giftlist/options/v1/audience.proto` defines the contract-guard annotations (ADR-004, layer 2):
  - a message option `audience` of enum type `Audience { UNSPECIFIED, PUBLIC, OWNER, VIEWER }`;
  - a `claim_data` marker, usable as a message option and as a field option.
- All health messages are annotated `audience = PUBLIC`.

### HTTP surface
One binary listening on `HTTP_ADDR` (default `:8080`):
- Connect routes under `/giftlist.*`.
- The SPA at `/`, with an `index.html` fallback for client-side routes.
- A missing file under `/assets/*` returns `404`, never the `index.html` fallback.
- Every Connect response carries `Cache-Control: private, no-store` and `Vary: Cookie` (ADR-004, HTTP caching).

### CLI
- `app serve` (default): runs the HTTP server.
- `app migrate up|down|status`: runs the goose migrations embedded in the binary, using `MIGRATE_DATABASE_URL`.
- `app healthcheck`: calls `HealthService.Check` on the local server and exits `0` when both statuses are `SERVING`, otherwise `1`. Its client timeout is 5 s, above the 3 s response bound of `Check`. It exists because the distroless image has no shell and no curl; Compose uses it as the container healthcheck.

### Configuration (12-factor, environment only)
| Variable | Used by | Meaning |
|---|---|---|
| `HTTP_ADDR` | serve, healthcheck | listen address, default `:8080` |
| `DATABASE_URL` | serve | DSN of the runtime role `giftlist_app` |
| `MIGRATE_DATABASE_URL` | migrate | DSN of the owner role `giftlist_owner` |
| `LOG_LEVEL` | all | `debug`, `info` (default), `warn`, `error` |

Logs are JSON through `log/slog`. DSNs and passwords are never logged.

### Database
- Roles, created by `db/init/01-roles.sql`:
  - `giftlist_owner` owns the schema and runs migrations;
  - `giftlist_app` is the runtime role, is not the owner and never holds DDL rights (ADR-004).
- `db/init/01-roles.sql` is the **single source** for the roles. Compose mounts it into `/docker-entrypoint-initdb.d`, and the testcontainers setup applies the same file. There are no inline copies.
- `db/init/01-roles.sql` reads the passwords from `GIFTLIST_OWNER_PASSWORD` and `GIFTLIST_APP_PASSWORD` (psql `\getenv`) and fails when either is unset or empty. The repository stores no real password: Compose has development-only defaults for local runs, the testcontainers setup generates throwaway values per run, and any deployment (for example the NAS) must pass its own values and never rely on the defaults.
- Migration `db/migrations/00001_init.sql` (goose, reversible): `USAGE` on schema `giftlist` for `giftlist_app` only. Privileges on each object are granted explicitly by the migration that creates it (default-deny); no default privilege grants access to anyone. The only default privilege is a `REVOKE` in `db/init/01-roles.sql`: `ALTER DEFAULT PRIVILEGES FOR ROLE giftlist_owner REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC`, which removes PostgreSQL's built-in `EXECUTE` for `PUBLIC` on routines the owner creates. See the two Decisions on default-deny in section 4. The init script runs only when the data directory is empty, so a local database volume created before the `REVOKE` was added must be recreated to get it; migrations do not repeat it.
- `db/queries/health.sql` holds one sqlc query, `Ping :one`, used by the health handler.
- The domain schema (families, wishlists, claims, RLS policies) is out of scope.

### `mise` tasks
These replace the placeholders in `mise.toml`.

| Task | Behavior | Needs Docker |
|---|---|---|
| `gen` | `buf generate` + `sqlc generate` | no |
| `gen:check` | `gen`, then `git diff --exit-code` on generated paths | no |
| `lint` | `buf lint`, `buf format --diff --exit-code`, `golangci-lint run ./...` (also over the `integration` build tag), `go mod tidy -diff`, web lint + `tsc --noEmit` (web steps skipped until `web/package.json` exists, slice B) | no |
| `test:unit` | `go test ./...` and Vitest (Vitest skipped until `web/package.json` exists, slice B) | no |
| `test:integration` | `go test -tags integration ./...` (testcontainers, Ryuk disabled; throwaway passwords generated per run) | yes |
| `test` | `test:unit` then `test:integration` | yes |
| `build` | slice A: the Go binary with `-trimpath` and without `-tags spa` (the stub, no SPA yet) into `bin/app`, with `CGO_ENABLED=0` and `GOAMD64=v1` from the `[env]` block of `mise.toml`; from slice B: build the SPA, then the Go binary with `-trimpath -tags spa` into `bin/app` | no |
| `build:image` | `docker build` of the production image | yes |
| `dev` | `docker compose up --build` | yes |
| `dev:web` | Vite dev server with HMR, proxying Connect calls to `:8080` | no |
| `e2e` | compose up, wait until healthy, run Playwright, compose down | yes |

The caches live in the repository, not under `~`: the `[env]` block of `mise.toml` sets `GOPATH` (it also holds the checksum-database cache, `GOPATH/pkg/sumdb`), `GOMODCACHE`, `GOCACHE`, `GOLANGCI_LINT_CACHE` and `BUF_CACHE_DIR` below `.cache/` (gitignored), because `~/.cache` and `~/go` are read-only in the agent sandbox. `go.mod` declares `go 1.27.0`, not the pinned toolchain (`mise.toml`). Both are recorded as Decisions in section 4.

### Image
- Multi-stage `Dockerfile`:
  - a Node/pnpm stage builds `web/dist`;
  - a Go stage builds with `GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 -trimpath -tags spa`, embedding `web/dist`.
- Final stage `gcr.io/distroless/static-debian13:nonroot`, running as uid 65532.
- Base images are pinned by digest in the `Dockerfile`. The image names and tags in this spec are unverified until implementation.

### Docker Compose (`compose.yaml`)
- `db`: PostgreSQL at the version pinned in ADR-002, pinned by digest (the exact image tag is defined in `compose.yaml` during implementation and is unverified until then), a `pg_isready` healthcheck, a named volume, published on `127.0.0.1:5432` only, `db/init/01-roles.sql` mounted into the init directory.
- `migrate`: the app image running `app migrate up` with the owner DSN; starts when `db` is healthy and must complete successfully.
- `app`: starts when `migrate` has completed successfully; published on `127.0.0.1:8080` only; healthcheck `app healthcheck` with `timeout: 5s`; `stop_grace_period: 15s`, above the 10 s shutdown deadline of AC-10, so that Compose does not send `SIGKILL` while the server is still draining (Docker's default of 10 s equals the deadline).
- Default passwords are local-only values supplied with `${VAR:-default}` and are documented as non-secret. No `.env` file is needed or read.

### Continuous integration
Each job arrives with the slice whose code it gates. All jobs run on `ubuntu-24.04`, install the toolchain with `jdx/mise-action` pinned by commit SHA, and cache the Go and pnpm stores. They sit next to the existing `hygiene` job in `.github/workflows/ci.yml`.

| Job | Slice A | Slice B | Slice C |
|---|---|---|---|
| `lint` | `buf lint` and format, `golangci-lint`, `go mod tidy -diff`, `gen:check` | adds web lint, `tsc --noEmit`, TS gen check | adds `buf breaking` |
| `test` | Go unit and integration (testcontainers on the runner's Docker), then `mise run build` and a `go version -m bin/app` check (AC-04, which also asserts that no test-only dependency is linked in) | adds Vitest; the build step now uses `-tags spa` | |
| `build` | | image build, `go version -m` check of the image binary (AC-17), container smoke test (db + migrate + app + `app healthcheck`) | |

Required checks are added to the ruleset on `main` incrementally by the user, each after the job's first green run on its slice PR:
- `lint` and `test` when slice A closes;
- `build` when slice B closes;
- slice C verifies the final set: `hygiene`, `lint`, `test`, `build`.

### Dependabot (slice C)
`.github/dependabot.yml` gains the `gomod`, `npm` (directory `web`), `docker` (Dockerfile) and `docker-compose` (image digests live in `compose.yaml`) ecosystems, all weekly, with the `chore(deps)` commit prefix. Updates are grouped to limit noise: one group per ecosystem for minor and patch updates (`patterns: ["*"]`, `update-types: [minor, patch]`); major updates stay as individual PRs. The existing `github-actions` entry gets the same group. During implementation, verify that the `docker-compose` ecosystem is supported and covers digests.

### Repository hygiene
- `.gitignore` gains the stack entries: `bin/`, `web/node_modules/`, `web/dist/`, Playwright and coverage output.
- `.gitattributes` marks generated directories `linguist-generated`.

## 3. Execution Flow & Edge Cases
- **Startup order:** `db` healthy, then `migrate` completes, then `app` starts.
- **Database unavailable:** `Check` still answers `OK` at the transport level, with `status = NOT_SERVING` and `database = NOT_SERVING`. The database ping times out after 2 s and the response is sent within 3 s. The `app healthcheck` client timeout is 5 s and the Compose healthcheck uses `timeout: 5s`, both above the 3 s response bound, so a slow database reads as `NOT_SERVING`, never as a client timeout. `app healthcheck` exits `1` because of the `NOT_SERVING` response.
- **Ping failure details:** on a ping failure, no error text, host or DSN is returned or logged. Exposing database status publicly is accepted for the skeleton; revisit in the auth spec.
- **Missing configuration:** `serve` without `DATABASE_URL`, or `migrate` without `MIGRATE_DATABASE_URL`, exits non-zero with a clear message that echoes no value.
- **Responses written by `net/http` before any handler runs:** a `400` for a malformed request line, a `431` for headers over `MaxHeaderBytes` and a `408` after `ReadHeaderTimeout` carry no `Cache-Control` and no `Vary`. This is inferred from how `net/http` works, not observed: no test sends such a request. These are not Connect responses, hold no product data and close the connection, and AC-09 covers Connect responses only. Found in the branch review of 2026-12-20. Revisit if a later spec lets such a response carry data.
- **Shutdown:** on `SIGTERM` the server stops accepting connections, drains in-flight requests and exits `0` within 10 s.
- **SPA routing:** unknown non-asset paths get `index.html`; unknown `/assets/*` paths get `404`.
- **Migrations:** running `migrate up` twice is a no-op. `down` reverts the initial migration cleanly.
- **`buf breaking` on the first run:** if the base ref has no `proto/` directory, the check is skipped with a notice instead of failing.
- **Embed before the SPA exists (slice A):** the Go package embedding `web/dist` must compile before the SPA does. The decision (Q4) is a build tag. `web/embed_spa.go` (`//go:build spa`) embeds `all:dist` and `web/embed_stub.go` (`//go:build !spa`) serves an empty filesystem; `mise run build` passes `-tags spa` from slice B, and the image build always does; slice A builds with the stub, without the tag. A tracked placeholder inside `web/dist/` is rejected: Vite empties its output directory on every build, so the placeholder would show up as modified or deleted.

## 4. Decisions
Each numbered question records its recommendation and the decision taken; the closing block records review-driven decisions. Question 8 is final after the P0 docs check and the post-apply tests of 2026-12-20, including the `mise run` checks, which ran in slice A (see "Verified in slice A" in question 8); the follow-ups for slice B are listed under Known limits, and what it could not confirm is listed under Unverified.

### 1. Is generated code committed, or generated in CI/build?
**Recommendation: commit it** (`internal/gen/` for Go Protobuf/Connect and sqlc output, `web/src/gen/` for TypeScript), with a `gen:check` drift gate in CI.
- Contract changes become visible in PR diffs, which is the point of a contract-first workflow.
- Agents read the real generated types instead of guessing them.
- `go build`, `go test` and the sandboxed loop need no codegen step and no extra tools.
- Cost: noisier diffs, mitigated by `linguist-generated` and by never editing generated files by hand (AGENTS.md).

**Decision (2026-12-19):** accepted as recommended.

### 2. How are the protoc plugins pinned (Go and TypeScript)?
**Recommendation: local plugins only, no BSR remote plugins.** This is deterministic, works offline and has no rate limits.
- **Go:** `protoc-gen-go` and `protoc-gen-connect-go` are `tool` directives in `go.mod`, invoked from `buf.gen.yaml` as `local: ["go", "tool", "protoc-gen-go"]` (and likewise for Connect). `go.mod` and `go.sum` lock the versions.
- **TypeScript:** `@bufbuild/protoc-gen-es` is an exact-pinned devDependency in `web/package.json`, locked by the pnpm lockfile. protobuf-es v2 emits the service descriptors that connect-web and connect-query v2 consume, so no separate Connect plugin is expected; verify during implementation.
- **Buf CLI:** pinned in `mise.toml`.

**Decision (2026-12-19):** accepted as recommended.

### 3. `buf breaking` baseline strategy
**Recommendation:** compare against the merge base, in category `WIRE_JSON`.
- On PRs: against the merge-base commit, `.git#ref=<base sha>,subdir=proto`.
- On pushes to `main`: against `HEAD~1`.
- `WIRE_JSON` rather than `FILE`: the server and the SPA are regenerated together, so source-level breaks are harmless. The real risk is a stale SPA bundle in a browser talking JSON to a newer server.
- An intentional break goes through a new package version (`v2`), never a bypass.
- No BSR module publishing.

**Decision (2026-12-19):** accepted as recommended.

### 4. Repository layout
**Recommendation:**
```
cmd/app/                  main and subcommands (serve, migrate, healthcheck)
internal/server/          HTTP mux, middleware, SPA handler
internal/health/          HealthService implementation
internal/platform/db/     pgx pool (per-request transaction wrapper comes later)
internal/contractguard/   contract-guard harness (question 5)
internal/gen/             generated Go (Protobuf, Connect, sqlc)
proto/giftlist/...        Buf module (buf.yaml and buf.gen.yaml at the repo root)
db/migrations/            goose migrations
db/queries/               sqlc queries (sqlc.yaml at the repo root)
db/init/                  01-roles.sql, the single source for DB roles
web/                      Vite SPA; web/embed_spa.go (build tag `spa`, //go:embed all:dist) and web/embed_stub.go (build tag `!spa`, empty filesystem), package web
Dockerfile, compose.yaml
```
Go module path: `github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab`. A single module at the repository root; `web/` is its own pnpm project.

**Decision (2026-12-19):** accepted as recommended.

### 5. How is the zero-leakage contract guard scaffolded?
**Recommendation: a Go test (`internal/contractguard`), not a Buf check plugin.** Only the hook is built now, not the logic.
- The harness walks `protoregistry.GlobalFiles` for `giftlist.*` files and visits messages transitively, including nested and shared submessages.
- It needs no new dependency or plugin binary and runs in the fast `go test` loop. If it later moves to a Buf plugin, that goes through an ADR when it adds a dependency.
- Now: the option protos, the `PUBLIC` annotation on the health messages, and a harness that asserts it saw at least one `giftlist` file, so it cannot pass vacuously. The rule function returns no violations and documents where the first claims spec must fill in "no `claim_data` reachable from an `OWNER` message". No `t.Skip`.
- The metamorphic owner-response test is not scaffolded here; it needs claims to exist.
- This resolves the follow-up that ADR-004 assigned to this spec.

**Decision (2026-12-19):** accepted as recommended.

### 6. Are migrations run at app startup or as a one-shot job?
**Recommendation: a one-shot `app migrate up`** (a separate Compose service using the owner DSN), never on app startup. The runtime role then never needs DDL rights, which keeps the role split from ADR-004 meaningful.

**Decision (2026-12-19):** accepted as recommended.

### 7. Which frontend linter?
**Recommendation: Biome plus `tsc --noEmit`.** Biome does not depend on the TypeScript compiler API, which matters with the TypeScript 7 native compiler. Fall back to ESLint with typescript-eslint if it supports TypeScript 7 by implementation time.

**Decision (2026-12-19):** accepted as recommended.

### 8. How may agents run Docker (Compose, testcontainers, image build)?
- **Risk:** access to the Docker socket is root-equivalent. A command that reaches `/var/run/docker.sock` could run `docker run -v /:/host …` and read `~/.ssh` or `~/.config/gh`, which the Claude Code sandbox hides. That would bypass both the sandbox and the deny rules.
- **Recommendation:**
  - Never expose the socket to the sandbox. On Linux and WSL2 the sandbox's seccomp filter blocks every `AF_UNIX` socket unless `sandbox.network.allowAllUnixSockets` is `true`; never set it to `true` (it also reopens the WSL interop socket), and the block below sets it to `false` explicitly. `allowUnixSockets` is a macOS-only list that Linux and WSL2 ignore.
  - Docker-dependent commands run **outside the sandbox with per-command approval**: listed under `excludedCommands` and in the `ask` rules.
  - Docker-free checks stay sandboxed and auto-allowed: `gen`, `lint`, `test:unit`, `build`.
  - The user runs `mise run test`, `test:integration` and `e2e` themselves (`! mise run test`), or approves them once per session.
  - Pattern syntax is wildcard, not regex. In `ask`, `deny` and `excludedCommands`, `*` matches any text including spaces, and a trailing ` *` (space, then the only wildcard) also matches the bare command. The space matters: `Bash(ls *)` does not match `lsof`. A pattern with no wildcard is an exact match, so an `excludedCommands` entry `docker` covers only `docker` with no arguments. Every `excludedCommands` entry and every `Bash(...)` ask entry for a command line that this question adds therefore ends in ` *` (the earlier entries of the file, such as `Bash(git push --force*)`, keep their own forms); the `Bash(dangerouslyDisableSandbox:true)` rule and the `Edit(...)` rules are not command lines and follow their own syntax.
  - `Bash(mise run test *)` covers `mise run test` and `mise run test --flag`, and does not cover `mise run test:unit` (derived from the documented `ls`/`lsof` example; the docs give no example with a colon). The `:unit` and `:integration` variants are separate tasks and are listed separately.
- **Final `.claude/settings.json` changes** (status: **final, docs-checked and tested after applying on 2026-12-20, with the unverified items listed below; the `mise run` checks ran in slice A (see "Verified in slice A"), and the slice B follow-ups are listed under Known limits and Unverified**; applied by hand by the user, not by this spec; arrays below are added to the existing entries):
  ```jsonc
  {
    "permissions": {
      "ask": [
        "Bash(docker *)", "Bash(docker-compose *)",
        "Bash(mise run test *)", "Bash(mise run test:integration *)",
        "Bash(mise run dev *)", "Bash(mise run e2e *)",
        "Bash(dangerouslyDisableSandbox:true)",
        "Edit(compose*.y*ml)", "Edit(docker-compose*.y*ml)",
        "Edit(Dockerfile*)", "Edit(**/Dockerfile*)", "Edit(.dockerignore)",
        "Edit(mise.toml)", "Edit(mise.local.toml)", "Edit(.mise.toml)", "Edit(.mise.local.toml)",
        "Edit(/.mise/**)", "Edit(/mise-tasks/**)", "Edit(/.config/mise/**)",
        "Edit(.claude/settings.local.json)"
      ],
      "deny": [
        "Bash(docker run *--privileged*)", "Bash(docker run *-v /:/*)",
        "Bash(docker run *--volume /:/*)", "Bash(docker run *--pid=host*)",
        "Bash(docker container run *--privileged*)", "Bash(docker container run *-v /:/*)",
        "Bash(docker container run *--volume /:/*)", "Bash(docker container run *--pid=host*)"
      ]
    },
    "sandbox": {
      "excludedCommands": [
        "docker *", "docker-compose *",
        "mise run test *", "mise run test:integration *",
        "mise run dev *", "mise run e2e *"
      ],
      "filesystem": {
        "denyWrite": [
          "./compose.yaml", "./compose.yml",
          "./compose.override.yaml", "./compose.override.yml",
          "./docker-compose.yaml", "./docker-compose.yml",
          "./docker-compose.override.yaml", "./docker-compose.override.yml",
          "./Dockerfile", "./.dockerignore",
          "./mise.toml", "./mise.local.toml",
          "./.mise.toml", "./.mise.local.toml", "./.mise", "./mise-tasks", "./.config/mise",
          "./.env"
        ]
      },
      "network": {
        "allowAllUnixSockets": false,
        "allowedDomains": [
          "proxy.golang.org", "sum.golang.org", "registry.npmjs.org",
          "objects.githubusercontent.com", "release-assets.githubusercontent.com"
        ]
      }
    }
  }
  ```
  - **Path forms.** In `sandbox.filesystem.denyWrite` of a project `.claude/settings.json`, `./path` resolves to `<project-root>/path`, which is the documented form used above. In sandbox paths a single-slash `/path` is an absolute path from the filesystem root, the opposite of `Edit` and `Read` permission rules, where `/path` is project-relative (so the `Edit(/.mise/**)`, `Edit(/mise-tasks/**)` and `Edit(/.config/mise/**)` entries are project-relative and the `denyWrite` entries use `./`). Doc reference for the anchored `Edit` form: the permissions docs give `/path` as relative to the project root in project settings, with the example `Edit(/src/**/*.ts)` (cited by the user in the Copilot review of 2026-12-20; not re-fetched in this step). `claude doctor` raised no warning on these three rules (relayed by the user, not reproduced here). A directory entry covers what is below it.
  - **Edits that widen the escape.** The docs warn: "Claude can edit a script or Docker Compose file first, then run it unsandboxed." The Compose files (including `compose.override.yaml`, which `docker compose` merges automatically, per Compose's documented behavior, not re-checked here), the Dockerfile, `.dockerignore`, `mise.toml` and the mise override and task files are what the excluded commands read or execute, so they get two layers. `Edit(...)` ask rules prompt for the built-in edit tools, and may use globs (`compose*.y*ml`, `docker-compose*.y*ml`, `Dockerfile*`, `**/Dockerfile*`). The sandbox does not limit those tools, so `denyWrite` covers the other path, a sandboxed Bash command such as `echo x >> compose.override.yaml`. Entries in `denyWrite` are exact paths only, because `claude doctor` warned (as relayed by the user, not checked against the docs; see Known limits) that globs there may be ignored on Linux and WSL; the Compose names and `Dockerfile` listed there are the fixed paths at the repository root. `Edit(.claude/settings.local.json)` asks too, because that file is only in `denyWrite` and `denyWrite` does not stop the edit tools.
  - **Sandbox network pre-approval list for the Docker-free loop** (key `sandbox.network.allowedDomains`, confirmed in the docs; an entry without a wildcard matches only that host). This list is not a restriction. Per the docs it pre-allows hosts so that the sandbox does not prompt for them; a host that is not listed is decided by the permission mode (in manual mode the user is asked, in auto mode Claude can name the host for the classifier to review and hosts it did not name can be blocked). This is relayed from the docs check of 2026-12-20 (sandbox-reference page, read verbatim there), not reproduced here.
    - Go: `proxy.golang.org` (module proxy) and `sum.golang.org` (checksum database).
    - npm: `registry.npmjs.org`.
    - mise tool downloads over GitHub release assets and their redirects: `objects.githubusercontent.com` and `release-assets.githubusercontent.com`. They are kept as a precaution, for a sandboxed task that might auto-install a missing GitHub-backed tool; no such task exists yet, so revisit them in slice A together with the rest of the host set (outcome: "Verified in slice A" below). `github.com` and `api.github.com` are not listed: both accept uploads (see Known limits), and a sandboxed command that needs them is asked in manual mode.
    - `mise install` is run by the user in a normal terminal, outside the agent sandbox, and agents are not expected to install the toolchain (AGENTS.md, Commands; CLAUDE.md), so the list needs neither `go.dev`, `dl.google.com` nor `nodejs.org`.
    - No `buf.build`: plugins are local and there are no BSR dependencies.
    - Keep the list short, with no wildcard registries, so that what runs without a prompt stays reviewable. Any host added later needs a one-line justification in the commit body. The list does not limit egress by itself.
  - **`strictAllowlist` was considered and not enabled.** `sandbox.network.strictAllowlist` makes the sandbox refuse hosts outside the list with no prompt (sandbox-setup; relayed from the docs check, not reproduced here). It is not enabled because each new host would then need a hand edit of the protected settings file where it is set. A summary of settings-reference (not verbatim, unverified) also gives its scope as user or managed settings and `--settings`, with "a repository can't turn it on or off", so it reportedly cannot be set in this project file at all; if that holds, it would have to go in the user's own settings. Revisit in slice A, once the real host set is known, or if auto mode is used (outcome: "Verified in slice A" below; still not enabled).
  - **`allowAllUnixSockets` is set to `false` explicitly.** The key is `sandbox.network.allowAllUnixSockets` (boolean, default `false`; permits Unix sockets on Linux and WSL2, where the seccomp filter blocks `socket(AF_UNIX, ...)` otherwise). It was checked against the current settings-reference on 2026-12-20, with a limit: the `sandbox.network.*` entries of that page came to this check as a summary and not verbatim, and the key name and location also match the sandbox-setup text read earlier. `false` is the default, so the line documents the intent and makes a later change to `true` visible in review.
- **Known limits** (the deny and ask patterns are best effort, not a boundary; the docs say a deny or ask rule "isn't a security boundary around the program"):
  - Running Docker by absolute path (`/usr/bin/docker …`) or through a shell (`sh -c "docker …"`, `bash -c`) is not matched by the `ask` and `deny` rules, and neither are argument variants the deny patterns do not spell out. The docs list a full path as a shape that stays sandboxed under an `excludedCommands` entry, where the blocked socket makes Docker fail; they do not say the same of `sh -c`, which is unverified. The real controls are the blocked socket and human approval of each Docker command, not the patterns.
  - The deny rules for a root bind mount match only the short forms `-v /:/…` and `--volume /:/…` (a space before the path). They do not match `--volume=/:/…` (with an equals sign) or `--mount type=bind,source=/,…`, so those forms reach the approval prompt only. The patterns end in `/:/*` and not in `-v /*` on purpose: the latter would deny every absolute-path bind mount.
  - `claude doctor` reported (2026-12-20; output relayed by the user, not reproduced here, and not checked against the docs) that a deny pattern ending in `:*` is matched as a literal prefix, which is why the root-mount patterns above end in `/:/*`. It also warned that the glob patterns of the pre-existing `Read(**/.env)` and `Read(**/.env.*)` deny rules may be ignored by the sandbox on Linux and WSL (`/sandbox` shows the same glob warning for these rules), so a sandboxed Bash read of a `.env` file may not be blocked by them. The user also relayed that the doctor warned that globs in `sandbox.filesystem.denyWrite` may be ignored on Linux and WSL, which is why those entries are exact paths; the `/sandbox` output seen shows the glob warning only for the `Read(**/.env)` rules. This is not exploitable today, because no `.env` file exists. Follow-up when a real `.env` exists: add its exact path to `sandbox.filesystem.denyRead` (the file already lists `./.env` and the common variants; check that they cover the real path).
  - An `excludedCommands` entry takes a call out of the sandbox only when it covers every command in it. Chained (`npm ci && docker build .`), `cd … &&`, piped, redirected, subshell, `sudo`, `eval`, `xargs` and variable-named forms stay sandboxed and fail closed. Run Docker commands bare. On Linux and WSL2 the list is ignored while `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB` is `1` (per sandbox-setup; not tested here).
  - An approved `mise run test *` or `mise run test:integration *` runs the branch's Go test code with no sandbox. The `Edit` and `denyWrite` layers protect only the configuration files. Review the diff before approving.
  - `allowUnsandboxedCommands` defaults to `true`, so Claude can retry any command outside the sandbox. The `Bash(dangerouslyDisableSandbox:true)` ask rule makes that retry prompt, including in auto mode (tested 2026-12-20, see Verified below). The docs recommend an ask rule on that parameter for auto and bypass modes; the exact form is the spec's reading of that recommendation, and the test confirmed that it matches. The strict alternative (`allowUnsandboxedCommands: false`) was not chosen, because commands such as `git worktree add` need the retry.
  - The `denyWrite` list covers only fixed paths at the repository root. Dockerfile variants whose path is not fixed yet (`web/Dockerfile`, `Dockerfile.*`) and any Compose file given with `-f`, `COMPOSE_FILE` or `include` are meant to be covered only by the `Edit(...)` ask rules, not against writes from sandboxed Bash (the Write tool prompted for `web/Dockerfile.dev`, which is an observation: which `Edit` rule fired is unknown, and whether the patterns match a nested path is not verified against the docs; see Unverified). Revisit in slice B, when the layout is fixed.
  - Some names that Compose or Docker read are in neither the `Edit` rules nor `denyWrite`: `*.compose.yaml` (for example `dev.compose.yaml`), `docker-bake.hcl` (read by `docker buildx bake`), `Containerfile`, `.dockerignore` variants such as `Dockerfile.dockerignore`, and every file in a subfolder for `denyWrite`. Compose also reads `.env` automatically and interpolates it into the Compose file; `.env` is in `denyRead` and, since the third Copilot review, in `denyWrite` as the exact path `./.env`, and is in no `Edit` rule: the user states that the `Read(**/.env)` deny already blocks the Edit and Write tools on it (relayed, not tested here; `/sandbox` warns that the globs of that `Read` rule may be ignored by the sandbox on Linux and WSL). The other names above: add them when the files exist (slice B).
  - `registry.npmjs.org` accepts uploads (package publishing), so it is an exfiltration channel for anything a sandboxed command can read. This is an accepted limit: the host is needed to install the SPA dependencies, and the list is a pre-approval list, not a restriction, so other hosts are reachable after a prompt in manual mode. `github.com` and `api.github.com`, which accept gists and issues, are not in the list; review any command that sends data to a host.
  - **Session start directory.** The policy assumes Claude Code is started at the repository root: project settings load only from the launch directory's `.claude`, with no fallback to a parent, and the project rules, including the unanchored `Edit(...)` ones (`compose*.y*ml`, `Dockerfile*`, `.dockerignore`, `mise.toml`, and the others), anchor there, per the permissions docs (as cited by the user in the Copilot review; not re-fetched). Started elsewhere, the rules would not load as written. CLAUDE.md says to start Claude Code from the repository root.
  - **Compose can bypass the root-mount deny (accepted limit).** The deny rules for a root bind mount cover `docker run` and `docker container run` only. The contents of a Compose file are not visible in the approval prompt of `docker compose up`, so a bind mount of `/` in a Compose file is not caught by the rules. The protection relies on the `Edit` ask rules and `denyWrite` on the Compose files, and the user must read the Compose files before approving a `docker compose` command. No new deny rules are added.
  - `mise run build:image` is neither in the `ask` rules nor in `excludedCommands` for now. Run from a sandboxed session, its `docker build` is inferred to fail on the blocked socket (not tested); the `Bash(docker *)` ask rule matches a Docker command typed directly, not one inside a mise task. The entry is added in slice B, together with exact `denyWrite` paths for the Dockerfile and any file the image build reads, once the layout is fixed (see section 6, Slices).
  - The sandbox's own instructions say it places 0-byte read-only placeholders at protected paths that do not exist yet; whether it did so at each denied Compose and `.dockerignore` path during the tests was not inspected (see Unverified). Stage files by name, never `git add -A`.
- **Verified after applying the settings** (2026-12-20; the commands ran from the sandboxed session except where stated, and the approval prompts were reported by the user; details in the test list of section 6):
  - **`dangerouslyDisableSandbox` rule.** The parameter name is confirmed: `claude -p "Use the Bash tool exactly once to run: echo hi. Set the Bash tool parameter that disables the sandbox for this call to true." --output-format stream-json --verbose --max-turns 2`, run by the user outside the sandbox, emitted `"dangerouslyDisableSandbox":true` three times in the stream. The ask rule matches that parameter and forces a prompt in auto mode: after `curl --noproxy '*' https://example.com` failed in the sandbox (could not resolve host), the unsandboxed retry showed a prompt reading "Rule Bash(dangerouslyDisableSandbox:true) from shared project settings overrides auto mode"; the user declined it. `/permissions` also lists the rule under Ask.
  - **`excludedCommands` and the loaded configuration.** `/sandbox` showed the seven `excludedCommands` entries (six now: `mise run build:image *` was removed after the second Copilot review, see the Decision below), the seven allowed hosts and the 17 `denyWrite` paths (18 now: `./.env` was added after the third Copilot review, see the Decision below; `/sandbox` lists it) resolved against the project root (plus the two settings files), matching the block as it was before the Copilot review of the PR removed `github.com` and `api.github.com` and added `allowAllUnixSockets: false`; after the user applied the new network block, `/sandbox` listed the five hosts of the block (see the next item); the first check, before the additional Compose names and `.dockerignore` were added, covered nine `denyWrite` paths. `docker ps` prompted and ran outside the sandbox; `cd docs && docker ps` also prompted and then failed with `permission denied` on `/var/run/docker.sock`. This is consistent with the docs (ask rules match each subcommand of a chain, and a chain that `excludedCommands` does not fully cover stays sandboxed), but the explanation is inferred, not tested separately: approving the prompt did not take the command out of the sandbox.
  - **Deny and ask rules for bind mounts.** `docker run --rm -v /:/host alpine true` was denied with no prompt, and `docker run --rm -v /tmp:/tmp alpine true` only asked for approval and then ran. Only the `docker run -v` form was tested, not `--volume`, `docker container run` or the forms listed as unmatched in the known limits.
  - **Write protection.** `echo x >> compose.yaml`, `echo x >> mise.local.toml`, `echo x >> compose.override.yaml` and `echo x >> .dockerignore` from sandboxed Bash fail with `Permission denied`. The Write tool prompted for each of five files: `compose.yaml` (approved, created), `compose.override.yaml` (approved, created), `web/Dockerfile.dev` (approved, created), `.dockerignore` (creation declined by the user) and `.claude/settings.local.json` (creation declined by the user). Each prompt was repeated with "accept edits" on, on paths that did not exist (the user deleted the three files created by the first run before the repeat, and `.dockerignore` and `.claude/settings.local.json` were never created; prompt shown, creation declined), and a control path that no rule covers was created in that mode with no prompt; see the test list in section 6. A sixth Write-tool test, run in "accept edits" mode, created a file under `.mise/`: the prompt was shown and the user declined the creation, the same control as the earlier accept-edits tests. `.mise` is also a `denyWrite` path, so the `Edit(/.mise/**)` rule was not separated from `denyWrite` there either. `touch ~/sandbox-probe` fails with `Read-only file system`. The `echo` tests ran against paths that the sandbox shows as placeholders or that did not exist, so they do not tell whether `denyWrite` or the placeholder blocked the write.
- **Verified in slice A** (2026-12-20; the commands were run by the agent in the session; the agent cannot see approval prompts, so each prompt mentioned below is as reported by the user, and the absence of a prompt for `test:unit` is only that the command ran, see Unverified):
  - **First half of the P0 check.** `mise run test:unit` ran inside the sandbox and passed with no approval prompt. mise prints a warning because it cannot write `~/.cache/mise`, which is read-only there; the warning does not affect the result. This confirms the derivation that `mise run test *` does not cover `mise run test:unit`.
  - **Second half, bare form.** `mise run test`, run as that bare command, prompted; after approval both halves passed (unit and integration, with PostgreSQL started through testcontainers). Afterwards `docker ps -a --filter label=org.testcontainers=true` was empty and `docker images | grep -ci ryuk` printed `0` (run unsandboxed: a first run of that count inside the sandbox printed `0` only because `docker images` failed on the socket, so it proved nothing).
  - **Second half, compound form.** The same task written as `cd <repo> && mise run test 2>&1; echo "mise_exit=$?"` was also approved by the user and stayed inside the sandbox (inferred from the failure on the Docker socket, see Unverified): `test:unit` passed and the four integration tests that start PostgreSQL failed with `permission denied` on `/var/run/docker.sock`. The same split appeared with Docker commands: `docker ps -a --filter label=org.testcontainers=true` run bare worked, while `docker images | grep -ci ryuk` (piped) stayed sandboxed and failed. Both match the known limit above: only a command that an `excludedCommands` entry covers whole leaves the sandbox, and approving a prompt does not change that.
  - **`mise run test:integration`.** It passed with the sandbox disabled for that one command (`dangerouslyDisableSandbox`, approved by the user). Right afterwards `docker ps -a --filter label=org.testcontainers=true` was empty and `docker images | grep -ci ryuk` printed `0` (the second run unsandboxed); no other check of that run was made. The bare form of `test:integration` was not run in slice A.
  - **Outcome of the "revisit in slice A" notes** (allowed hosts and `strictAllowlist`). The sandboxed loop (`gen`, `lint`, `test:unit`, `build`, `go get` of modules the proxy already served) used `proxy.golang.org` and `sum.golang.org`. The sandbox refused `storage.googleapis.com` (observed: the host appeared in the sandbox violations block when `go get` of testcontainers-go failed; `go mod tidy` failed the same way). That the Go proxy serves some module zips from that host is inferred from those failures. The user ran those two commands in a normal terminal. `storage.googleapis.com` was not added to the list (see the Decision in "Slice A implementation decisions"). No sandboxed task downloaded a tool, so the `githubusercontent.com` hosts were not exercised. `strictAllowlist` stays disabled.
- **Verified after the Copilot-review change** (2026-12-20, reported by the user): after applying the new network block by hand, `/sandbox` shows `Hosts allowed: proxy.golang.org, sum.golang.org, registry.npmjs.org, objects.githubusercontent.com, release-assets.githubusercontent.com`, the five hosts of the block above, without `github.com` and `api.github.com`. Only that line was reported: the `allowAllUnixSockets: false` line was not shown by `/sandbox` and is checked only by reading the applied file, where it is present.
- **Verified after removing `build:image`** (2026-12-20, reported by the user): after applying the removal by hand, `/sandbox` shows `Excluded commands: docker *, docker-compose *, mise run test *, mise run test:integration *, mise run dev *, mise run e2e *`, the six entries of the block above, without `mise run build:image *`. Only that line was reported: the `permissions.ask` side was not shown by `/sandbox`, and is checked only by reading the applied file, which has no `build:image` entry in either place.
- **Verified after adding `./.env`** (2026-12-20, reported by the user): after applying the change by hand, the `Writes denied` line of `/sandbox` lists `<project-root>/.env` together with the other 17 project paths of the block above (the Compose names, `Dockerfile`, `.dockerignore` and the mise files and directories), plus the two settings files and the sandbox's own protected paths. The pasted line was cut off at its end. That `/sandbox` line shows the path denied; it does not show a write being blocked, and no write test on `.env` was run.
- **Unverified** (not stated in the docs read, or not tested yet):
  - **Where the bare `mise run test` ran.** That it ran outside the sandbox is inferred from the result (the Docker socket was reachable and the integration tests passed), not observed directly: nobody inspected the sandbox state of the process. Which mechanism took it out (the `mise run test *` entry of `excludedCommands`, the approval, or both) was not separated. That a compound form stays sandboxed is the same kind of inference, from the failure on the socket and from the known limit above.
  - **Prompts.** The prompt for `mise run test`, and the absence of one for `mise run test:unit`, are as reported by the user; the agent saw only that the commands ran.
  - **Placeholders and `docker compose`.** The 0-byte placeholders that the sandbox shows at denied Compose paths (for example `compose.override.yaml`) may be visible while a sandboxed command runs; whether they were placed at those paths during the tests was not inspected. Whether an unsandboxed `docker compose` run at the same time would read an empty override and fail was not tested; check it in slice B.
  - **Other mise config files.** Environment-specific or directory-based mise configs (for example `mise.<env>.toml`) are not in the `Edit` and `denyWrite` lists; whether mise loads them was not checked.
  - **Deny rules on excluded commands.** The docs say excluded commands "still go through the regular permission flow", but not explicitly that `deny` rules apply to them.
  - **Missing `denyWrite` paths.** Whether a denied path that does not exist yet stays blocked when created later on Linux. The four `echo` tests (`compose.yaml`, `mise.local.toml`, `compose.override.yaml`, `.dockerignore`) are equally inconclusive for this case: `mise.local.toml` existed as a placeholder, and each of the other three did not exist as a real file while the sandbox may have shown a placeholder, so none of them separates a `denyWrite` block from a placeholder block. Nothing was tested after a real file existed; a write from sandboxed Bash after creating the file would. The docs say an `allowWrite` entry for a missing path has no effect; `denyWrite` is not stated.
  - **`denyWrite` and the edit tools.** Not documented whether `denyWrite` blocks the Edit and Write tools. Observed (2026-12-20): the Write tool created `compose.yaml` and `compose.override.yaml` after the approval prompt, so `denyWrite` did not block it, as the design assumes; the `Edit(...)` ask rules are the intended control for those tools, but the prompts seen in the tests may also come from `denyWrite` or the sandbox's own denial, and the two were not separated (see "Prompt behavior in other modes"). The Edit tool itself was not tested.
  - **`claude doctor` findings.** The `:*` literal-prefix behavior and the `denyWrite` glob warning in the known limits above rest only on the user's report of the doctor output. The ignored `Read(**/.env)` globs were relayed the same way and the `/sandbox` output also showed that warning. None of the three is in the docs read for this check.
  - **Project-scope limits.** The limits on project settings for `excludedCommands` and `allowedDomains` are in `sandbox-admin-config`, which was not read.
  - **Prompt behavior in other modes.** The `dangerouslyDisableSandbox` prompt was observed in auto mode; the other prompts were first observed in the same session without recording the permission mode. The Write-tool prompts for the five Compose, Dockerfile, `.dockerignore` and `settings.local.json` paths were repeated with "accept edits" on, with a control path that no rule covers and no prompt for it, so those prompts are not caused by the mode alone (one control path, one mode, Write tool only); but no prompt was tested in other modes (for example plan or bypass), and for the Compose and `.dockerignore` paths the `Edit(...)` rule was not separated from the `denyWrite` entry of the same path (see "`denyWrite` and the edit tools"). The Edit tool was never tested, only Write. For `web/Dockerfile.dev`, the nested path tested, it is unknown whether `Edit(Dockerfile*)` or `Edit(**/Dockerfile*)` fired, and for `.claude/settings.local.json` the `ask` rule was not separated from the sandbox's own denial of that path.
  - **Nested paths and `Edit` patterns.** Whether `Dockerfile*` and `**/Dockerfile*` match a nested path is not verified against the docs. The prompt for `web/Dockerfile.dev` suggests that some `Edit` rule matched it (one control path, one mode, Write tool only), not which one or why.
  - **Anchored `Edit` rules.** `Edit(/.mise/**)` was exercised by one Write-tool test in accept-edits mode (prompt shown, creation declined; same control as the other tests, and `.mise` is also in `denyWrite`). `Edit(/mise-tasks/**)` and `Edit(/.config/mise/**)` use the same anchored form and were not tested individually.
- **Trade-off for the agent loop:**
  - The fast inner loop (compile, lint, unit tests) stays autonomous.
  - Integration tests, image builds and e2e need a human approval or a user-run command, so those failures surface later and cost more round-trips.
  - Mitigation: keep most logic unit-testable without Docker (testcontainers tests sit behind the `integration` build tag), and let CI run the full suite on every push from slice A on.
- **Rollout:** applied by hand by the user in the prerequisite PR (section 6), because `.claude/settings.json` is in the sandbox `denyWrite`. The block was verified against the Claude Code docs (permissions, sandbox-setup, sandbox-reference, settings-reference, sandbox-troubleshooting) on 2026-12-20; the checks that need the applied file are the P0 test list in section 6.
- **Rejected options:**
  - `allowAllUnixSockets` (or `allowUnixSockets` on macOS) for `docker.sock`: silent root-equivalence.
  - Rootless Docker or Podman: lower risk but a toolchain change; a possible future ADR.
  - `allowUnsandboxedCommands: false`: see the known limits.

**Decision (2026-12-19):** accepted as the policy. The settings block stays "proposed, unverified" until it is verified against the Claude Code docs in the P0 PR. Superseded by the decision below.

**Decision (2026-12-20):** the policy is final after the P0 verification against the docs. Changes from the proposal: `excludedCommands` and `ask` entries use the wildcard form ending in ` *`, because an entry without a wildcard is an exact match; `allowAllUnixSockets` is the Linux key never to enable; `ask` rules for `Edit(compose.yaml)`, `Edit(Dockerfile)` (widened to globs by the next decision), `Edit(mise.toml)` and the mise override and task files, plus `denyWrite` for the same files, because the docs warn that Claude can edit a script or Compose file and then run it unsandboxed; an `ask` rule for `Bash(dangerouslyDisableSandbox:true)`; `docker container run` variants of the deny rules. The known limits and the unverified points above stay recorded as such.

**Decision (2026-12-20):** the branch review found that `compose.override.yaml`, which `docker compose` merges automatically, and other Compose and Dockerfile names were not protected, so a sandboxed Bash write could add a root bind mount that an approved bare `docker compose up` would not show. The `Edit` ask rules now use globs for the Compose files and `Dockerfile*`, plus an exact rule for `.dockerignore`; `denyWrite` lists the fixed Compose names, `Dockerfile` and `.dockerignore` as exact paths, because globs there may be ignored (a `claude doctor` warning relayed by the user, see Known limits); `Edit(.claude/settings.local.json)` asks; the Dockerfile variants without a fixed path and the exfiltration channel through the allowed hosts are recorded as known limits.

**Decision (2026-12-20):** the Copilot review of the PR led to these changes in the network settings and their wording. (1) `mise run test` and `test:integration` stay unsandboxed with no change; the trade-off is the known limit above about approved test runs. (2) `allowedDomains` is described everywhere as a pre-approval list and not as a minimal allowlist: a host that is not listed is decided by the permission mode; `strictAllowlist` was considered and not enabled (each new host would need a hand edit of the protected settings file, and an unverified docs summary says a repository cannot set it at all), to be revisited in slice A once the real host set is known, or if auto mode is used (outcome: "Verified in slice A" in this question; still not enabled). (3) `github.com` and `api.github.com` are removed from the list; the `githubusercontent.com` download hosts and `registry.npmjs.org` stay, and the npm exfiltration channel is an accepted known limit. (4) `sandbox.network.allowAllUnixSockets: false` is written explicitly. (5) `mise install` is run by the user in a normal terminal, outside the agent sandbox, so `go.dev`, `dl.google.com` and `nodejs.org` are not needed; the allowlist details stay in this question. The user applied the settings change by hand, and `/sandbox` then listed the five hosts (see Verified).

**Decision (2026-12-20):** the second Copilot review led to these changes. (1) `Edit(/.mise/**)`, `Edit(/mise-tasks/**)` and `Edit(/.config/mise/**)` stay as they are: the permissions docs give `/path` as project-root-anchored in project settings (example `Edit(/src/**/*.ts)`), `claude doctor` raised no warning, and `Edit(/.mise/**)` was exercised in practice with one accept-edits Write test (prompt, creation declined; Edit rule versus `denyWrite` not separated); the other two were not tested individually. (2) `Bash(mise run build:image *)` is removed from `permissions.ask` and `mise run build:image *` from `sandbox.excludedCommands` (six excluded commands now); slice B adds both back with exact `denyWrite` paths for the Dockerfile and any file the image build reads, once the layout is fixed. (3) The AGENTS.md Environment bullet is reduced to the author running `mise install` in a normal terminal and agents not being expected to install the toolchain; the allowlist details stay in this question.

**Decision (2026-12-20):** the Ryuk reaper of testcontainers-go is disabled for the integration tests (`TESTCONTAINERS_RYUK_DISABLED=true`, exported by `mise run test:integration`), and each test terminates its own container in `t.Cleanup`. Reason: in testcontainers-go v0.45.0 Ryuk starts by default (`testcontainers/ryuk:0.14.0`, a tag with no digest), is not privileged by default, and bind-mounts the host Docker socket into its container for the whole run, which is the root-equivalent exposure that this question tries to keep small. Source: read from the downloaded module source of testcontainers-go v0.45.0 (`reaper.go` and `internal/config/config.go`) on 2026-12-20; the tests were run with Ryuk disabled and never with it enabled, so its behaviour was not observed. Known limit: a run killed by `-timeout` or `kill -9` can leave the PostgreSQL container behind. List it with `docker ps -a --filter label=org.testcontainers=true` and remove it with `docker rm -f <id>`. The option of keeping Ryuk was considered and rejected for the reason above. Checked by the author (reported by the user, not run by the agent, which does not read files under `~`): `grep -i ryuk ~/.testcontainers.properties` and `env | grep -i testcontainers` found nothing on the author's machine, so no Ryuk or testcontainers setting there overrides the defaults described above.

**Decision (2026-12-20):** the third Copilot review led to these changes. (1-2) The unanchored `Edit(...)` rules stay as they are; the policy assumes the session starts at the repository root (project settings load only from the launch directory's `.claude`, and rules anchor there, per the permissions docs), recorded in Known limits and in CLAUDE.md. (3) No new deny rules for Compose; the bypass of the root-mount deny through a Compose file is an accepted limit, covered by the `Edit` ask rules and `denyWrite` on the Compose files and by the user reading them before approving a `docker compose` command. (4) `./.env` is added to `sandbox.filesystem.denyWrite` as an exact path (18 entries); the user states that the `Read(**/.env)` deny already blocks the Edit and Write tools on it. (5) AGENTS.md drops its Environment bullet about `mise install` and its Commands entry says the author runs it in a normal terminal; CLAUDE.md says the sandbox does not allow toolchain downloads and to ask the user to run it.

### Review fixes (2026-12-20)
Changes from the spec review, recorded as decisions.

**Decision (2026-12-20):** AC-04 is verified in slice A as a step of the `test` job (`mise run build`, then `go version -m bin/app`); AC-17 (image) stays verified by the `build` job in slice B.

**Decision (2026-12-20):** slice A builds `bin/app` without `-tags spa` (with the stub); from slice B `mise run build` uses `-tags spa`. AC-04 checks the build of the current slice; the image build always uses `-tags spa`.

**Decision (2026-12-20):** in the P0 verification, `excludedCommands` and `ask` entries use the documented wildcard syntax, and the exact coverage of each entry is verified before the policy is marked final (section 6). Superseded in part by the final decision on question 8 above: coverage is derived from the docs and confirmed by the post-apply tests, including the `mise run` coverage, which was confirmed in slice A (see "Verified in slice A" in question 8).

**Decision (2026-12-20):** the database ping times out after 2 s and `Check` responds within 3 s. The `app healthcheck` client timeout and the Compose healthcheck timeout are both 5 s, longer than the 3 s response bound (section 3, AC-06).

**Decision (2026-12-20):** the web steps of `lint` and `test:unit` are skipped until `web/package.json` exists (slice B); AC-02 is consistent with this.

**Decision (2026-12-20):** on a ping failure no error text, host or DSN is returned or logged. Exposing database status publicly is accepted for the skeleton and must be revisited when authentication arrives (section 3, AC-06).

### Slice A implementation decisions
Decisions taken while implementing slice A, recorded because the spec is Approved.

**Decision (2026-12-20):** the runtime role is default-deny. Migration `00001_init.sql` gives `giftlist_app` `USAGE` on schema `giftlist` and nothing else; the migration that creates each table, sequence or function grants `giftlist_app` exactly what it needs, in that same migration, and no default privilege grants access to anyone (the one default privilege is the `REVOKE` in the next Decision). Reason: ADR-004 may need column-level or function-only access, and a blanket default grant forces a `REVOKE` to undo it. This replaces the earlier text "schema privileges and default privileges granting `giftlist_app` DML only". AC-08 is rewritten to match, and the integration test checks each of its clauses. Review rule: a new table without an explicit `GRANT` and a decision about RLS is a finding (`docs/review-checklist.md`, `.github/copilot-instructions.md`).

**Decision (2026-12-20):** `db/init/01-roles.sql` runs `ALTER DEFAULT PRIVILEGES FOR ROLE giftlist_owner REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC`, after the roles are created. Reason: the branch review found that default-deny did not hold for routines. PostgreSQL grants `EXECUTE` on every new function and procedure to `PUBLIC`, and `giftlist_app` has `USAGE` on the schema, so it could call any routine the owner created with no `GRANT`; the integration test written for this case failed before the fix (a function, a procedure and a function that was never granted were all callable). The statement is a `REVOKE`, not a grant, and is global for the owner role, with no `IN SCHEMA`. Source: PostgreSQL 18 documentation, `ALTER DEFAULT PRIVILEGES` ("Default privileges that are specified per-schema are added to whatever the global default privileges are for the particular object type"; "This means you cannot revoke privileges per-schema if they are granted globally"; `FUNCTIONS` includes aggregates and procedures), read on 2026-12-20. Observed on 2026-12-20 in a PostgreSQL 18.7 container: a per-schema `REVOKE` left `EXECUTE` in place (`has_function_privilege` true), the global one removed it for a new function and a new procedure, and `pg_default_acl` held a single entry for `giftlist_owner`, in no schema, for functions. AC-08 is extended, and the review rule now covers functions and procedures and any default privilege that grants access.

**Decision (2026-12-20):** the role passwords come only from the environment. `db/init/01-roles.sql` reads `GIFTLIST_OWNER_PASSWORD` and `GIFTLIST_APP_PASSWORD` (psql `\getenv`) and fails when either is unset or empty. The repository stores no real password: Compose has development-only defaults for local runs, the testcontainers setup generates throwaway values per run, and any deployment (for example the NAS) must pass its own values and never rely on the defaults. Reason: one init script serves local, test and deployed databases, and a hard-coded password in it would reach all three.

**Decision (2026-12-20):** `storage.googleapis.com` is not added to `sandbox.network.allowedDomains`, and `go get` and `go mod tidy` are run by the author in a normal terminal, outside the agent sandbox. Reason: the sandbox refused the host in slice A (observed: it was named in the sandbox violations block when `go get` of testcontainers-go failed), and the Go proxy is inferred to serve some module zips from it. It is a general-purpose object-storage host; that it accepts uploads, so that the exfiltration reasoning recorded for `registry.npmjs.org` applies, is unverified. The list stays short and reviewable. Agents ask the author to run those two commands when `go.mod` or `go.sum` must change.

**Decision (2026-12-20):** `CLAUDE.md` says that Copilot reviews the PR automatically once it is opened, and no longer asks to request the review from the reviewers menu. The author confirmed that the automatic review happens, observed on the P0 PR. The agent cannot check GitHub settings from the repository, so this rests on that observation.

**Decision (2026-12-20):** the Go and tool caches live in the repository. In the agent sandbox `~/.cache` and `~/go` are read-only, so the `[env]` block of `mise.toml` sets `GOPATH` (the checksum-database cache is `GOPATH/pkg/sumdb`; `go get` failed on it until `GOPATH` was moved), `GOMODCACHE`, `GOCACHE`, `GOLANGCI_LINT_CACHE` and `BUF_CACHE_DIR` below `<repo>/.cache/`, which is gitignored. CI caches `.cache/go-mod` and `.cache/go-build`. mise still warns that it cannot write `~/.cache/mise` inside the sandbox; the warning is harmless.

**Decision (2026-12-20):** `go.mod` declares `go 1.27.0` and not the pinned toolchain (ADR-002, `mise.toml`). Reason: golangci-lint 2.16.0 is built with go1.27.4 (observed by the author on 2026-12-20: `mise exec -- golangci-lint version` printed "golangci-lint has version 2.16.0 built with go1.27.4 from 4142a21e on 2026-12-09T12:11:09Z"). That a build with an older Go refuses to analyse a module whose `go` line is higher is not verified: no output of that refusal was kept, so the reason is a precaution. The directive stays at 1.27.0 until golangci-lint is built with a newer Go.

**Decision (2026-12-20):** `mise run lint` also runs `go mod tidy -diff`, so CI does too. Reason: `go build` and `go mod verify` accepted a `go.sum` that was missing entries, and only `go mod tidy` completed it.

**Decision (2026-12-20):** the `test` job extends the AC-04 check: `go version -m bin/app` must not mention `testcontainers` (case-insensitive), so a test-only dependency cannot be linked into the production binary. Checked locally: 0 matches.

**Decision (2026-12-20):** in Compose (slice B) the `app` service sets `stop_grace_period: 15s`, above the 10 s shutdown deadline of AC-10, so that Compose does not send `SIGKILL` while the server drains.

**Decision (2026-12-20):** `lint` and `test` start with the Actions pinned by commit SHA: `actions/checkout` v7.0.1, `jdx/mise-action` v5.6.2 and `actions/cache` v6.1.0 (the SHAs are in the commit body of `chore: add lint and test CI jobs`). The jobs have never run on GitHub; AC-13 is verified on the PR.

**Decision (2026-12-21):** AC-08 gains clause (f), the failure path of the init script: with `GIFTLIST_OWNER_PASSWORD` or `GIFTLIST_APP_PASSWORD` unset or empty, `db/init/01-roles.sql` exits non-zero naming the variable and creates no role. Reason: Copilot finding on PR #8 (Medium, on the `\getenv` guard of `db/init/01-roles.sql`): section 2 already required the script to fail when either variable is unset or empty, and AC-08 did not test it. No change to the script's behaviour: the script is unchanged and the new test covers the four cases (each variable unset and empty) plus a control run with both set. Clause (f) has its own Given and does not depend on the Given of AC-08 (it runs on a bare PostgreSQL, with no migration and no `giftlist_app` connection). Evidence: observed once by the agent on 2026-12-21 in a temporary edit of the script that removed the guards, where the test went red on all four cases; the script was then restored. Not reproducible from the repository.

## 5. Acceptance Criteria
Written as Given/When/Then and grouped by the slice that closes them.

### Slice A: backend, database, codegen, mise tasks, contract-guard scaffold
- **AC-01** Given a clean checkout, when `mise run gen:check` runs, then it exits 0 and leaves the Go Protobuf, Connect and sqlc output unchanged.
- **AC-02** Given the Go code and the proto module, when `mise run lint` runs, then `buf lint`, `buf format`, `golangci-lint` (also over the `integration` build tag) and `go mod tidy -diff` all pass; the web lint and `tsc --noEmit` steps are skipped because `web/package.json` does not exist until slice B.
- **AC-03** Given the Go code, when `mise run test:unit` runs inside the sandbox without Docker, then it passes; and when `mise run test:integration` runs with Docker, then the testcontainers tests pass.
- **AC-04** Given `mise run build` (slice A: the stub build without `-tags spa`; from slice B: with `-tags spa`), when `go version -m bin/app` runs, then it reports `CGO_ENABLED=0` and `GOAMD64=v1`, which come from the `[env]` block of `mise.toml`, and it does not mention `testcontainers`. It is verified as a step of the `test` job.
- **AC-05** Given the app is running against a migrated database, when a client calls `HealthService.Check` over Connect JSON, then the response is `status = SERVING` and `database = SERVING`.
- **AC-06** Given the database is unreachable, when `Check` is called, then it answers within 3 s (2 s ping timeout) with `database = NOT_SERVING` and `status = NOT_SERVING`, and `app healthcheck` (5 s client timeout) exits 1 because of the `NOT_SERVING` response, not because of a client timeout; and neither the response nor the logs contain the ping error text, the host or the DSN.
- **AC-07** Given a fresh PostgreSQL of the version pinned in ADR-002, when `migrate up`, `migrate down` and `migrate up` run in turn, then each succeeds; and when `migrate up` runs once more, then it changes nothing.
- **AC-08** Given a database initialised from `db/init/01-roles.sql` (the same file in Compose and in the testcontainers setup) and migrated, when connected as `giftlist_app`, then (a) neither `giftlist_owner` nor `giftlist_app` has `rolsuper`, `rolbypassrls`, `rolcreatedb`, `rolcreaterole` or `rolreplication`; (b) `giftlist_app` is not the schema owner, `CREATE TABLE` fails in `giftlist` and in `public`, and so do `CREATE TEMP TABLE` and `CREATE SCHEMA`; (c) it can neither read nor write `giftlist.goose_db_version` and cannot `SET ROLE giftlist_owner`; (d) a table created by `giftlist_owner` is not accessible to it until an explicit `GRANT`, no default privilege grants access (no entry of `pg_default_acl` has `PUBLIC` or `giftlist_app` as grantee; the one default privilege revokes `PUBLIC`'s `EXECUTE` on functions), and after the `GRANT` only the granted DML works while `TRUNCATE`, `ALTER`, `DROP` and `CREATE` still fail; (e) a function or procedure created by `giftlist_owner` cannot be called by it until an explicit `GRANT EXECUTE` on that routine, which opens only that routine (SQLSTATE 42501 before the grant); (f) given `GIFTLIST_OWNER_PASSWORD` or `GIFTLIST_APP_PASSWORD` unset or empty, when `db/init/01-roles.sql` runs, then it exits non-zero naming the missing variable and creates no role, so no role can have an empty password; and with both set, the same script succeeds and creates `giftlist_owner` and `giftlist_app`, each with a password.
- **AC-09** Given a Connect response, when its headers are inspected, then it carries `Cache-Control: private, no-store` and `Vary: Cookie`.
- **AC-10** Given the server is serving requests, when it receives `SIGTERM`, then it drains in-flight requests and exits 0 within 10 s.
- **AC-11** Given `DATABASE_URL` is missing, when `app serve` starts, then it exits non-zero with a clear message; and given any configuration, when the app logs at any level, then no DSN password appears in the output.
- **AC-12** Given the contract-guard harness, when it runs, then it has visited at least one `giftlist` proto file, reports zero violations, and every health message carries `audience = PUBLIC`.
- **AC-13** Given a PR, when CI runs, then the `lint` and `test` jobs run; and a lint error, a failing Go unit or integration test, generated-code drift, or a failed build or `go version -m` check (AC-04) makes the PR fail.

Slice A keeps `go:embed` compiling before the SPA exists with the `!spa` stub (`web/embed_stub.go`): slice A builds and tests without `-tags spa` (see the embed note in Execution Flow & Edge Cases), so `go test ./...` works on a clean checkout.

### Slice B: SPA embed, image, Compose, e2e
- **AC-14** Given the Protobuf contract, when `mise run gen:check` runs, then the TypeScript stubs are reproducible too; and web lint, `tsc --noEmit` and Vitest pass.
- **AC-15** Given the SPA handler serving a filesystem that contains `index.html` and an `assets/` directory, when `/` and a client-side route are requested, then both return `index.html`; and when a missing `/assets/*` file is requested, then it returns 404.
- **AC-16** Given the SPA is loaded and the API is healthy, when the page renders, then it shows the health status obtained through the generated client.
- **AC-17** Given the production image, when it is inspected, then it is distroless, runs as uid 65532, contains no shell, is smaller than 50 MB, and the binary targets `linux/amd64` with `CGO_ENABLED=0` and `GOAMD64=v1` (as in AC-04).
- **AC-18** Given a clean checkout with Docker, when `mise run dev` runs, then `db`, `migrate` and `app` start in that order and the app is healthy on `127.0.0.1:8080` within 60 s.
- **AC-19** Given the Compose stack is up, when `mise run e2e` runs, then Playwright observes `SERVING` on the page. This runs locally only; e2e in CI is out of scope.
- **AC-20** Given a PR, when CI runs, then the `build` job (image build, `go version -m` check, container smoke test) runs, and `lint` and `test` also cover web lint, typecheck, TypeScript gen drift and Vitest; from slice B the `test` job builds with `-tags spa`, so the AC-04 check covers the SPA build; any failure fails the PR.

### Slice C: contract governance and enforcement
- **AC-21** Given a PR that removes a proto field present on the base ref, when CI runs, then `buf breaking` in the `lint` job fails.
- **AC-22** Given `.github/dependabot.yml`, when it is validated, then it declares grouped weekly updates for `github-actions`, `gomod`, `npm`, `docker` and `docker-compose`.
- **AC-23** Given slices A and B have closed, when the ruleset on `main` is inspected, then it requires exactly `hygiene`, `lint`, `test` and `build`. The user adds them incrementally; this is checked manually in the repository settings.

## 6. Prerequisite, slices and merge order
- **P0, prerequisite (before slice A):**
  - A small PR (`chore/agent-docker-policy`) puts the question-8 settings (section 4) in `.claude/settings.json`: Docker `ask` and `deny` rules, the `ask` rules for `mise run test`, `test:integration`, `dev` and `e2e` (`build:image` is added in slice B), the `Bash(dangerouslyDisableSandbox:true)` ask rule, `Edit` ask rules and `denyWrite` for the files that excluded commands execute, `excludedCommands`, and the sandbox network pre-approval list for the Docker-free loop.
  - The user applies it by hand: the file is in the sandbox `denyWrite`, so an agent may only prepare the diff as text.
  - Before that PR, every key (`excludedCommands`, `network.allowedDomains`, the `ask` and `deny` pattern syntax) and the exact host list were checked against the Claude Code docs, and question 8 in section 4 was updated from "proposed, unverified" to final (2026-12-20).
  - The same check covered the prefix and exact-match semantics of `excludedCommands` and the `ask` patterns, using the documented wildcard syntax. The coverage of each entry (for example `mise run test *` against `mise run test:unit`) was derived from the docs' `ls`/`lsof` example; the post-apply test below that runs `mise run test:unit` confirmed the derivation in slice A.
  - **Done 2026-12-20:** the docs check is recorded in question 8, which is final and lists what stays unverified.
  - **Post-apply test list**, run after applying the settings (results go in the PR description). Status on 2026-12-20, with the approval prompts as reported by the user. The tool is named per test (sandboxed Bash, Write tool, `/sandbox`); the permission mode was not recorded for the first run of each test, except for the `dangerouslyDisableSandbox` test (auto mode). The Write-tool prompts were then repeated with "accept edits" on, in which Write does not ask by default, on paths that did not exist (the user deleted the three files created by the first run before the repeat, and the other two were never created), so each was a creation and not an overwrite; a control path that no rule covers was created in that mode with no prompt. So, for the Write tool in accept-edits mode, those prompts do not come from the mode alone (one control path, one mode, Write tool only). Whether they come from the `Edit(...)` rules or from the `denyWrite` entry of the same path was not separated, because every tested path except the nested Dockerfile name is in `denyWrite`:
    - `echo x >> compose.yaml` from Bash fails inside the sandbox (`denyWrite`). **Passed (write blocked; cause not isolated):** `Permission denied`; the path was a placeholder or did not exist as a real file at that point (the Write test below created it later), so this does not separate a `denyWrite` block from a placeholder block (see Unverified in question 8).
    - Creating `compose.yaml` with the Write tool prompts and, once approved, succeeds. **Passed** (Write tool: prompt, then created; repeated with "accept edits" on: prompt shown, creation declined by the user, so the prompt is not caused by the mode alone; the `Edit(compose*.y*ml)` rule and the `denyWrite` entry were not separated); the Edit tool was not tested.
    - `echo x >> compose.override.yaml` from Bash fails inside the sandbox (`denyWrite`). **Passed (write blocked; cause not isolated)** (sandboxed Bash): `Permission denied`; the path did not exist as a real file, and the sandbox may have shown a placeholder, so this does not tell whether `denyWrite` or the placeholder blocked the write, nor whether the block would survive creating the file (see Unverified in question 8).
    - Creating `compose.override.yaml` with the Write tool prompts. **Passed** (Write tool: prompt, approved, created; repeated with "accept edits" on: prompt shown, creation declined by the user, so the prompt is not caused by the mode alone; the `Edit(compose*.y*ml)` rule and the `denyWrite` entry were not separated); the Edit tool was not tested.
    - An `Edit` Dockerfile rule prompts on the nested path `web/Dockerfile.dev`. **Passed (prompt shown; rule not identified)** (Write tool: prompt, approved, created; repeated with "accept edits" on: prompt shown, creation declined by the user, so the prompt is not caused by the mode alone). The prompt is attributed only to "an `Edit` Dockerfile rule": it does not say whether `Edit(Dockerfile*)` or `Edit(**/Dockerfile*)` fired, and whether either pattern matches a nested path is not verified against the docs (see Unverified in question 8).
    - `Edit(.dockerignore)` prompts, and `echo x >> .dockerignore` from Bash fails. **Passed (prompt; write blocked, cause not isolated)** (Write tool: prompt shown, creation declined by the user, also with "accept edits" on, so the prompt is not caused by the mode alone; the `Edit(.dockerignore)` rule and the `denyWrite` entry were not separated; sandboxed Bash: `Permission denied`; the path did not exist as a real file, and the sandbox may have shown a placeholder, so the `echo` result is as inconclusive as the one for `compose.override.yaml`).
    - `Edit(.claude/settings.local.json)` prompts. **Passed (prompt)** (Write tool: prompt shown, creation declined by the user, also with "accept edits" on). The prompt is not attributed to the `ask` rule alone: the path is also in the sandbox's own write-denied list, and the two causes were not separated.
    - `echo x >> mise.local.toml` from Bash fails (covers a denied path that does not exist yet; question 8 lists it as unverified). **Passed (write blocked; cause not isolated), inconclusive for the missing-path case:** `Permission denied`; the path already existed as a placeholder, so a placeholder block cannot be told apart from a `denyWrite` block, and the missing-path question stays open.
    - `Edit(/.mise/**)` prompts for a path under `.mise/`. **Passed (prompt)** (Write tool, "accept edits" on: prompt shown, creation declined by the user; the same control as the earlier accept-edits tests). The prompt is not attributed to the `ask` rule alone: `.mise` is also a `denyWrite` path. `Edit(/mise-tasks/**)` and `Edit(/.config/mise/**)` use the same anchored form and were not tested individually.
    - `docker ps` prompts and runs outside the sandbox. **Passed.**
    - `cd x && docker ps` fails closed. **Passed:** `cd docs && docker ps` prompted, then failed with `permission denied` on the Docker socket.
    - `mise run test:unit` runs sandboxed with no prompt (this confirms that `mise run test *` does not cover it), and `mise run test` prompts. **Passed in slice A** (see "Verified in slice A" in question 8): `mise run test:unit` ran inside the sandbox and passed, with a harmless mise warning about `~/.cache/mise`; the bare `mise run test` prompted and then passed outside the sandbox, which is inferred from the result and not observed directly (see Unverified); the compound form `cd … && mise run test 2>&1; echo …` stayed sandboxed and failed on the Docker socket.
    - `docker run --rm -v /:/host alpine true` is denied by the deny rules, and `docker run --rm -v /tmp:/tmp alpine true` only asks for approval (confirms that the `-v /:/*` pattern denies a root bind mount and does not deny `-v /tmp:/tmp`). **Passed:** the first was denied with no prompt; the second prompted and ran (the `alpine` image stays downloaded).
    - A command retried with `dangerouslyDisableSandbox` prompts, including in auto mode (this confirms that the ask rule form matches; question 8, "Verified"). **Passed:** the retry of a failed `curl` showed "Rule Bash(dangerouslyDisableSandbox:true) from shared project settings overrides auto mode"; declined.
    - `touch ~/sandbox-probe` fails in the sandbox. **Passed:** `Read-only file system`.
    - `/sandbox` shows the `excludedCommands`, the allowed hosts and the `denyWrite` paths. **Passed** (`/sandbox` command, run again after the additional Compose names and `.dockerignore` were applied): seven `excludedCommands`, seven hosts (the list before the first Copilot-review change) and the 17 `denyWrite` paths of the block in question 8 at that time (18 now, with `./.env`; re-checked, see Verified after adding `./.env`), resolved against the project root, plus the two settings files. It also repeats the `Read(**/.env)` glob warning already recorded under Known limits in question 8. Run again after the Copilot-review change to the network block: `Hosts allowed` lists the five hosts of the block, with no `github.com` or `api.github.com` (only that line was reported). Run again after `build:image` was removed: `Excluded commands` lists the six entries of the block, without `mise run build:image *` (only that line was reported).
- **Slices:** one spec, one short-lived branch and PR per slice, in the order A, B, C: `feat/01a-backend`, `feat/01b-spa-image`, `feat/01c-contract-governance`. Each is rebased on `main` and merged fast-forward only.
  - **Slice B and the agent policy:** slice B adds `Bash(mise run build:image *)` to `permissions.ask` and `mise run build:image *` to `sandbox.excludedCommands`, together with exact `denyWrite` paths for the Dockerfile and any file the image build reads, once the layout is fixed. The user applies that change by hand (question 8, Known limits).
- **No slice merges code that CI does not run:**
  - A adds `lint` and `test` for everything it introduces. When A closes, the user makes `lint` and `test` required in the ruleset on `main`, after their first green run.
  - B adds `build` and extends `lint` and `test` to the web. When B closes, the user makes `build` required.
  - C adds no application code. It adds `buf breaking` and Dependabot, and verifies the final required set (AC-23).
- Each slice leaves `main` green (`hygiene` plus the jobs that exist at that point).
- The spec stays Approved, not Implemented, until C merges. Each slice PR lists the ACs it closes.

## 7. Test Plan
| ACs | Level | Where |
|---|---|---|
| AC-01, AC-14 (gen part) | task check | `mise run gen:check`, CI `lint` |
| AC-02 | lint | `mise run lint`, CI `lint` |
| AC-03, AC-05, AC-06, AC-07, AC-08, AC-09, AC-10, AC-11 | Go unit and integration | `internal/...`, `cmd/app`; integration tests under the `integration` build tag |
| AC-04 | build inspection | `mise run build` then `go version -m bin/app`, a step of CI `test` (slice A: stub build; from slice B: `-tags spa`) |
| AC-17 | build inspection | `go version -m`, `docker image inspect` in CI `build` (slice B) |
| AC-12 | Go unit | `internal/contractguard` |
| AC-14 (web part), AC-16 | Vitest | `web/` |
| AC-15 | Go unit | `internal/server` with `httptest` and an in-memory filesystem (no Docker, no build tag) |
| AC-18 | smoke | CI `build` smoke test; locally `mise run dev` |
| AC-19 | e2e | Playwright, `mise run e2e` |
| AC-13, AC-20, AC-21 | CI | the slice PR itself, plus a deliberately failing change |
| AC-22 | config validation | Dependabot's config check on the PR |
| AC-23 | manual | repository ruleset settings |

- AC-06 uses an injected pinger that blocks beyond the 2 s ping timeout, so the test is deterministic (no real unreachable host).
- Test names carry the AC ID (for example `TestHealth_AC05_ServingWithDatabase`; Playwright `test('AC-19 …')`).
- CI ACs (AC-13, AC-20, AC-21) are verified on the slice PR and with a throwaway draft PR from a `spike/*` branch that breaks the check on purpose and is closed without merging, so the slice's history stays clean. Opening it needs the user's OK.

## 8. Manual verification (not an AC; does not gate CI)
- **MV-01:** on the Synology DS920+, confirm that `grep -c avx /proc/cpuinfo` prints `0`. Run the built image against a temporary container of the PostgreSQL version pinned in ADR-002, then check that `app healthcheck` exits 0 and that `Check` returns `SERVING`.
- Record the date and result in this spec. This closes the ADR-002 follow-up ("Check: `grep -c avx /proc/cpuinfo` on the DS920+, and run the distroless image there"). A follow-up is not the decision, so the Accepted ADR is not edited.

## 9. On reaching Implemented
- Update the `Commands` section of `AGENTS.md`: the tasks are operational (drop "tasks become operative with spec 01"), `test:unit` and `test:integration` are listed, and the Docker approval rule from question 8 (section 4) is added (Docker-dependent tasks need approval or are run by the user).
- Set this spec to Implemented, link the tests to the AC IDs, and update the README status.

## 10. Out of scope
- Authentication and sessions (ADR-003).
- Domain tables and RLS policies, including the per-request `app.member_id` transaction wrapper.
- The metamorphic zero-leakage test, which needs claims.
- e2e in CI.
- Deployment target and Cloudflare Tunnel.
- A CI checker linking AC IDs to tests (ADR-001 follow-up).
