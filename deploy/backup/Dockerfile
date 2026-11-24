# Backup and restore tools: pg_dump/pg_restore/psql (same major as the server), aws-cli, age.
ARG PG_VERSION=17.11
FROM postgres:${PG_VERSION}-alpine
RUN apk add --no-cache aws-cli age
# The roles script of the core image; `restore` runs it before loading the dump.
COPY --from=core docker/initdb/01-roles.sh /opt/01-roles.sh
COPY backup.sh /usr/local/bin/ctxflow-backup
ENTRYPOINT ["ctxflow-backup"]
CMD ["daemon"]
