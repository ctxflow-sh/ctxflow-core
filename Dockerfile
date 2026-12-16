# syntax=docker/dockerfile:1
# ctxflow-core image. Commands: (default) server (migrates first in the default `auto` upgrade mode), `migrate`, `rebuild`, `bootstrap-roles` (see docker/entrypoint.sh).
ARG NODE_VERSION=24

# The output is plain JS (no native addons), so it is built on the host architecture even for arm64.
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-alpine AS build
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
# postinstall runs `nitropack prepare`, which needs the sources; skip it here (the build prepares).
RUN --mount=type=cache,target=/root/.local/share/pnpm/store \
    pnpm install --frozen-lockfile --ignore-scripts
COPY . .
RUN pnpm build && pnpm check:bundle
# Third-party notices (Nitro drops the LICENSE files of the packages it traces). Shipped at
# /licenses/THIRD_PARTY_NOTICES.txt; the server route /third-party-notices.txt reads it at runtime.
RUN node scripts/third-party-notices.ts /notices/THIRD_PARTY_NOTICES.txt
# The notices step read the source maps; nothing at runtime does. Drop them and the build-time OpenAPI
# documents (the server generates the public spec at runtime), so the image ships no extra build artifacts.
RUN find .output -name '*.map' -type f -delete && rm -rf .output/openapi
# The migrate command: one file with the postgres driver inside, so the image needs no node_modules.
# The shipped migrations drop their whole-line SQL comments (design notes stay in the source repo); the
# statement-breakpoint markers are kept because the applier splits statements on them.
RUN pnpm exec esbuild scripts/db-migrate.ts --bundle --platform=node --format=esm --target=node24 \
      --banner:js="import { createRequire } from 'node:module'; const require = createRequire(import.meta.url);" \
      --outfile=/tools/db-migrate.mjs \
 && cp -r server/db/migrations /tools/migrations \
 && sed -i -E '/^[[:space:]]*--/{/-->[[:space:]]*statement-breakpoint/!d}' /tools/migrations/*.sql \
 && cp docker/initdb/01-roles.sh /tools/01-roles.sh
# The rebuild command (span:rebuild): the same, one self-contained file.
RUN pnpm exec esbuild server/cli/span-rebuild.ts --bundle --platform=node --format=esm --target=node24 \
      --banner:js="import { createRequire } from 'node:module'; const require = createRequire(import.meta.url);" \
      --alias:#shared=./shared --log-level=warning \
      --outfile=/tools/span-rebuild.mjs

FROM node:${NODE_VERSION}-alpine
# psql runs the roles script.
RUN apk add --no-cache postgresql-client \
 && mkdir /licenses && apk list --installed > /licenses/apk-packages.txt
# `auto`: the server start applies the migrations first (docker/entrypoint.sh).
ENV NODE_ENV=production HOST=0.0.0.0 PORT=3000 CTXFLOW_UPGRADE_MODE=auto
WORKDIR /app
COPY --from=build /src/.output .output
COPY --from=build /tools tools
COPY --from=build /notices/THIRD_PARTY_NOTICES.txt /licenses/THIRD_PARTY_NOTICES.txt
COPY LICENSE /licenses/LICENSE
COPY ee/LICENSE /licenses/ee/LICENSE
COPY docker/entrypoint.sh /usr/local/bin/ctxflow-entrypoint
USER node
EXPOSE 3000
ENTRYPOINT ["ctxflow-entrypoint"]
