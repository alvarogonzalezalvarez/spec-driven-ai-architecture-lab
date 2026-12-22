# Production image (spec 01, Image): the SPA, the Go binary with the SPA embedded
# (-tags spa), and a distroless runtime. `mise run build:image` builds it and
# checks it against AC-17.
#
# Every base is pinned by the digest of the multi-platform index its tag points
# to (the first "Digest:" line of `docker buildx imagetools inspect <image>:<tag>`),
# not by a platform manifest. To update one, run that command, then change the
# digest here together with the tag and the date in the comment above it.
#
# The Node, Go and pnpm versions in this file repeat mise.toml [tools] and, for
# pnpm, the "packageManager" of web/package.json. They are updated by hand.
# internal/repocheck fails `mise run test:unit` when a FROM or RUN line differs
# from mise.toml; the versions written in comments are not checked. The `RUN
# test` lines make the build fail when a pinned digest holds another version.

# --- SPA: web/dist -----------------------------------------------------------
# node:26.15.1-bookworm-slim, index digest, checked 2026-12-21.
# Update: docker buildx imagetools inspect node:26.15.1-bookworm-slim
FROM node:26.15.1-bookworm-slim@sha256:91800df00693b328158b9ed5ed77eb28d63afdba500fed37789eed57dc17e214 AS web

ENV CI=true
# The digest, not the tag, decides which image is used.
RUN test "$(node --version)" = "v26.15.1"

# pnpm 12.30.1, the version of web/package.json "packageManager", from the npm
# registry with the base image's npm. Lifecycle scripts stay off, as in
# `mise run web:install`. Observed with this setup: `pnpm --version` works with
# `sh -c`, and without network, using the optional @pnpm/exe.linux-x64 package
# that npm installed; `docker run --entrypoint pnpm` fails with "exec format
# error". The build only uses RUN, which has a shell. The tarball is verified by
# npm against the registry, not by a hash pinned in this repository.
RUN npm install --global --ignore-scripts pnpm@12.30.1
RUN test "$(pnpm --version)" = "12.30.1"

WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile --ignore-scripts
COPY web/index.html web/tsconfig.json web/vite.config.ts ./
COPY web/src ./src
RUN pnpm build

# --- Go binary with the SPA embedded -----------------------------------------
# golang:1.27.5-bookworm, index digest, checked 2026-12-21.
# Update: docker buildx imagetools inspect golang:1.27.5-bookworm
FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build

ENV GOTOOLCHAIN=local
RUN test "$(go env GOVERSION)" = "go1.27.5"

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
# An explicit list of what `go build ./cmd/app` reads: a path that is missing
# breaks the build instead of passing unnoticed. db/ holds the migrations that
# db/embed.go embeds.
COPY cmd ./cmd
COPY internal ./internal
COPY db/embed.go ./db/embed.go
COPY db/migrations ./db/migrations
COPY spike-ac20-missing ./spike-ac20-missing
COPY web/embed_spa.go web/embed_stub.go ./web/
COPY --from=web /src/web/dist ./web/dist
# The flags of `mise run build`, with the target spelled out. -buildvcs=false so
# that the result does not depend on whether .git is in the build context.
RUN GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 \
    go build -trimpath -buildvcs=false -tags spa -o /out/app ./cmd/app

# --- Runtime -----------------------------------------------------------------
# gcr.io/distroless/static-debian13:nonroot, index digest, checked 2026-12-21.
# Update: docker buildx imagetools inspect gcr.io/distroless/static-debian13:nonroot
# AC-17 requires this to be the last FROM, with no alias.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

COPY --from=build /out/app /app
USER 65532:65532
EXPOSE 8080
# No shell in this image: both forms below are exec forms. Compose overrides CMD
# for `migrate up`.
ENTRYPOINT ["/app"]
CMD ["serve"]
