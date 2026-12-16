#!/bin/sh
# Image entrypoint. First argument picks the command; anything else is run as given.
#   (none) | serve   start the server
#   migrate          apply the migrations as the owner role (CTXFLOW_DATABASE_MIGRATION_URL)
#   rebuild          project the ledger into span again (CTXFLOW_DATABASE_URL, app role); options: see `rebuild --help`
#   bootstrap-roles  create the four roles (CTXFLOW_ADMIN_URL, CTXFLOW_OWNER_PASSWORD, CTXFLOW_APP_PASSWORD)
set -eu
cmd="${1:-serve}"
[ "$#" -gt 0 ] && shift
case "$cmd" in
  serve) exec node .output/server/index.mjs "$@" ;;
  migrate) exec node tools/db-migrate.mjs tools/migrations "$@" ;;
  rebuild) exec node tools/span-rebuild.mjs "$@" ;;
  bootstrap-roles) exec sh tools/01-roles.sh "$@" ;;
  *) exec "$cmd" "$@" ;;
esac
