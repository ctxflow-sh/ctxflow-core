# syntax=docker/dockerfile:1
# ctxflow-core image: the Go core (one static binary, web app embedded). Commands: (default) serve (migrates first in the default `auto` upgrade mode), `migrate`, `rebuild`, `bootstrap-roles` (see docker/entrypoint.sh).
ARG NODE_VERSION=24
ARG GO_VERSION=1.27

# The web app: plain static files, so it is built on the host architecture even for arm64.
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-alpine AS web
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
# postinstall runs `nitropack prepare`, which needs the sources; skip it (vite does not need it).
RUN --mount=type=cache,target=/root/.local/share/pnpm/store \
    pnpm install --frozen-lockfile --ignore-scripts
COPY . .
# Hidden source maps list the npm packages inside the bundle (go/tools/notices); they are moved out of the web app.
RUN pnpm exec vite build --sourcemap hidden \
 && mkdir /maps \
 && find dist/app -name '*.map' -exec mv -t /maps {} +

# The binary: CGO off, so it needs no libc. Cross-compiled for the target platform on the host architecture.
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION} AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=0.0.0-dev
WORKDIR /src
COPY go/go.mod go/go.sum go/
RUN --mount=type=cache,target=/go/pkg/mod cd go && go mod download
COPY go go
COPY --from=web /src/dist/app dist/app
COPY --from=web /src/node_modules/.pnpm /npm/node_modules/.pnpm
COPY --from=web /maps /maps
COPY licenses licenses
COPY public public
# `make spa` copies the web app and public/ into the package go:embed reads.
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    make -C go spa \
 && cd go \
 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/ctxflow ./cmd/ctxflow \
 && cd tools/notices \
 && go run . -binary /out/ctxflow -maps /maps -npm-root /npm -licenses /src/licenses -out /out/THIRD_PARTY_NOTICES.txt

# Alpine, not distroless: `bootstrap-roles` is a shell script that runs psql, and the compose healthcheck uses busybox wget.
FROM alpine:3.23
# psql runs the roles script.
RUN apk add --no-cache postgresql-client \
 && adduser -D -u 10001 ctxflow \
 && mkdir /licenses && apk list --installed > /licenses/apk-packages.txt
# `auto`: the server start applies the migrations first (docker/entrypoint.sh).
ENV HOST=0.0.0.0 PORT=3000 CTXFLOW_UPGRADE_MODE=auto
WORKDIR /app
COPY --from=build /out/ctxflow /usr/local/bin/ctxflow
COPY docker/initdb/01-roles.sh /app/tools/01-roles.sh
COPY --from=build /out/THIRD_PARTY_NOTICES.txt /licenses/THIRD_PARTY_NOTICES.txt
COPY LICENSE /licenses/LICENSE
COPY ee/LICENSE /licenses/ee/LICENSE
COPY docker/entrypoint.sh /usr/local/bin/ctxflow-entrypoint
USER ctxflow
EXPOSE 3000
ENTRYPOINT ["ctxflow-entrypoint"]
