#!/bin/sh
# Image entrypoint. First argument picks the command; anything else is run as given.
#   (none) | serve   start the server; `ctxflow serve` applies the migrations first with CTXFLOW_UPGRADE_MODE=auto (the
#                    default, in the image and in the binary; needs CTXFLOW_DATABASE_MIGRATION_URL)
#   migrate          apply the migrations as the owner role (CTXFLOW_DATABASE_MIGRATION_URL)
#   rebuild          project the ledger into span again (CTXFLOW_DATABASE_URL, app role); options: see `rebuild --help`
#   setup            first admin, organization, project, keys and sample data without a browser (CTXFLOW_DATABASE_URL,
#                    CTXFLOW_BASE_URL); options: see `setup --help`
#   reset-password   print a single-use password reset link for a user, no mail (CTXFLOW_DATABASE_URL,
#                    CTXFLOW_BASE_URL); options: see `reset-password --help`
#   bootstrap-roles  create the five roles (CTXFLOW_ADMIN_URL, CTXFLOW_OWNER_PASSWORD, CTXFLOW_APP_PASSWORD)
#   version | --version  print the version
#   --help | -h | help  print this list of commands
#
# Every command is the binary's own: this script only maps the first argument. CTXFLOW_UPGRADE_MODE: auto | schema-manual | manual (only `serve` reads it).
set -eu
cmd="${1:-serve}"
[ "$#" -gt 0 ] && shift

case "$cmd" in
  serve) exec ctxflow serve "$@" ;;
  migrate) exec ctxflow migrate "$@" ;;
  rebuild) exec ctxflow span rebuild "$@" ;;
  setup) exec ctxflow setup "$@" ;;
  reset-password) exec ctxflow reset-password "$@" ;;
  version | --version) exec ctxflow "$cmd" "$@" ;;
  --help | -h | help)
    cat <<'EOF_HELP'
image commands (first argument; none means serve):
  serve            start the server (applies the migrations first in the default upgrade mode)
  migrate          apply the migrations as the owner role
  rebuild          project the ledger into span again
  setup            first admin, organization, project, keys and sample data, no browser
  reset-password   print a single-use password reset link for a user, no mail
  bootstrap-roles  create the database roles
  version          print the version (also --version)
  help             print this text

EOF_HELP
    exec ctxflow help
    ;;
  bootstrap-roles) exec ctxflow bootstrap-roles "$@" ;;
  *) exec "$cmd" "$@" ;;
esac
