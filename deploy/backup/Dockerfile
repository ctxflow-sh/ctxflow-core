# Backup and restore tools: pg_dump/pg_restore/psql (same major as the server), aws-cli, age, and the ctxflow binary.
ARG PG_VERSION=17.11
ARG CTXFLOW_VERSION
# The core image of the same version: `restore` runs its `ctxflow bootstrap-roles` before loading the dump.
FROM ghcr.io/ctxflow-sh/ctxflow-core:${CTXFLOW_VERSION} AS core

FROM postgres:${PG_VERSION}-alpine
RUN apk add --no-cache aws-cli age
# A static binary: it runs on this Alpine image.
COPY --from=core /usr/local/bin/ctxflow /usr/local/bin/ctxflow
COPY backup.sh /usr/local/bin/ctxflow-backup
ENTRYPOINT ["ctxflow-backup"]
CMD ["daemon"]
