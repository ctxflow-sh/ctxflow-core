#!/bin/sh
# Image entrypoint. First argument picks the command; anything else is run as given.
#   (none) | serve   start the server; with CTXFLOW_UPGRADE_MODE=auto (the image default) apply the
#                    migrations first (needs CTXFLOW_DATABASE_MIGRATION_URL)
#   migrate          apply the migrations as the owner role (CTXFLOW_DATABASE_MIGRATION_URL)
#   rebuild          project the ledger into span again (CTXFLOW_DATABASE_URL, app role); options: see `rebuild --help`
#   setup            first admin, organization, project, keys and sample data without a browser (CTXFLOW_DATABASE_URL,
#                    CTXFLOW_BASE_URL); options: see `setup --help`
#   bootstrap-roles  create the five roles (CTXFLOW_ADMIN_URL, CTXFLOW_OWNER_PASSWORD, CTXFLOW_APP_PASSWORD)
#   --help | -h | help  print this list of commands
#
# CTXFLOW_UPGRADE_MODE: auto | schema-manual | manual. Only `serve` reads it.
set -eu
cmd="${1:-serve}"
[ "$#" -gt 0 ] && shift

# Applies the migrations before the server starts, in `auto` mode. Fails the container on any error.
upgrade_schema() {
  case "${CTXFLOW_UPGRADE_MODE:-auto}" in
    auto)
      if [ -z "${CTXFLOW_DATABASE_MIGRATION_URL:-}" ]; then
        echo "[ctxflow] CTXFLOW_UPGRADE_MODE=auto applies the migrations at start and needs CTXFLOW_DATABASE_MIGRATION_URL (the owner-role connection). Set it, or set CTXFLOW_UPGRADE_MODE=schema-manual and run the 'migrate' command yourself." >&2
        exit 1
      fi
      # A child, so TERM and INT (docker stop) reach it: `sh` as PID 1 ignores them otherwise.
      ctxflow migrate &
      child=$!
      trap 'kill -TERM "$child" 2>/dev/null' TERM INT
      status=0
      wait "$child" || status=$?
      if [ "$status" -ne 0 ] && kill -0 "$child" 2>/dev/null; then wait "$child" || status=$?; fi
      trap - TERM INT
      [ "$status" -eq 0 ] || exit "$status"
      ;;
    schema-manual | manual) ;;
    *)
      echo "[ctxflow] CTXFLOW_UPGRADE_MODE must be one of: auto, schema-manual, manual (got '${CTXFLOW_UPGRADE_MODE}')." >&2
      exit 1
      ;;
  esac
}

case "$cmd" in
  serve)
    upgrade_schema
    exec ctxflow serve "$@"
    ;;
  migrate) exec ctxflow migrate "$@" ;;
  rebuild) exec ctxflow span rebuild "$@" ;;
  setup) exec ctxflow setup "$@" ;;
  --help | -h | help)
    cat <<'EOF_HELP'
image commands (first argument; none means serve):
  serve            start the server (applies the migrations first in the default upgrade mode)
  migrate          apply the migrations as the owner role
  rebuild          project the ledger into span again
  setup            first admin, organization, project, keys and sample data, no browser
  bootstrap-roles  create the database roles
  help             print this text

EOF_HELP
    exec ctxflow help
    ;;
  bootstrap-roles) exec sh /app/tools/01-roles.sh "$@" ;;
  *) exec "$cmd" "$@" ;;
esac
