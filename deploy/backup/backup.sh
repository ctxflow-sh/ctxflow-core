#!/bin/sh
# ctxflow backup and restore. Runs in the backup image (pg tools, aws-cli, age).
#   daemon               one backup a day at CTXFLOW_BACKUP_HOUR_UTC (default command)
#   now                  one backup now, then prune old ones
#   list                 list the backups in the bucket
#   restore <key|latest> restore a backup into an EMPTY database (CTXFLOW_RESTORE_DB, default ctxflow_restore);
#                        an encrypted backup needs the age private key on stdin (run with -T: < backup.key)
# Connection: the libpq environment (PGHOST, PGPORT, PGUSER, PGPASSWORD, PGDATABASE, PGSSLMODE), so no
# password is in a command line. The dump runs as that admin: the owner role has FORCE ROW LEVEL SECURITY and no BYPASSRLS, so a
# dump as the owner would fail or (with --enable-row-security) silently drop rows. A superuser or BYPASSRLS
# role reads every row; `check_admin` refuses any other role.
set -eu

: "${PGHOST:?PGHOST is required (libpq environment of the admin)}"
: "${PGUSER:?PGUSER is required}"
: "${PGPASSWORD:?PGPASSWORD is required}"
PREFIX="${CTXFLOW_BACKUP_S3_PREFIX:-ctxflow}"
RETENTION_DAYS="${CTXFLOW_BACKUP_RETENTION_DAYS:-14}"
HOUR="${CTXFLOW_BACKUP_HOUR_UTC:-3}"
RETRY_SECONDS="${CTXFLOW_BACKUP_RETRY_SECONDS:-3600}"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

log() { echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) backup: $*"; }
die() { log "ERROR: $*" >&2; exit 1; }

# AWS_* variables configure aws-cli; the endpoint and addressing style come from our variables.
s3_setup() {
  : "${CTXFLOW_BACKUP_S3_BUCKET:?CTXFLOW_BACKUP_S3_BUCKET is required}"
  : "${AWS_ACCESS_KEY_ID:?CTXFLOW_BACKUP_S3_ACCESS_KEY is required}"
  : "${AWS_SECRET_ACCESS_KEY:?CTXFLOW_BACKUP_S3_SECRET_KEY is required}"
  export AWS_DEFAULT_REGION="${CTXFLOW_BACKUP_S3_REGION:-us-east-1}"
  # Many S3-compatible providers reject the newer default checksums.
  export AWS_REQUEST_CHECKSUM_CALCULATION=when_required AWS_RESPONSE_CHECKSUM_VALIDATION=when_required
  if [ -n "${CTXFLOW_BACKUP_S3_PATH_STYLE:-}" ]; then
    export AWS_CONFIG_FILE="$WORK/aws-config"
    printf '[default]\ns3 =\n    addressing_style = path\n' >"$AWS_CONFIG_FILE"
  fi
}

# Wrapper: adds --endpoint-url when set.
s3() {
  if [ -n "${CTXFLOW_BACKUP_S3_ENDPOINT:-}" ]; then
    aws --endpoint-url "$CTXFLOW_BACKUP_S3_ENDPOINT" s3 "$@"
  else
    aws s3 "$@"
  fi
}

s3_base() { echo "s3://$CTXFLOW_BACKUP_S3_BUCKET/$PREFIX"; }

check_admin() {
  ok=$(psql -Atc "select rolsuper or rolbypassrls from pg_roles where rolname = current_user")
  [ "$ok" = "t" ] || die "the admin role must be a superuser or have BYPASSRLS: a dump as any other role would omit rows protected by row-level security"
}

backup_once() {
  s3_setup
  check_admin
  db=$(psql -Atc "select current_database()")
  ts=$(date -u +%Y%m%dT%H%M%SZ)
  name="ctxflow-$db-$ts.dump"
  # One directory per attempt, removed on exit: a failed attempt must not leave a dump behind.
  dir="$WORK/attempt"
  rm -rf "$dir"
  mkdir "$dir"
  file="$dir/$name"
  log "dumping $db"
  pg_dump --format=custom --no-password --file "$file" || die "pg_dump failed"
  pg_restore --list "$file" >/dev/null || die "the dump does not read back"
  if [ -n "${CTXFLOW_BACKUP_AGE_RECIPIENT:-}" ]; then
    age --recipient "$CTXFLOW_BACKUP_AGE_RECIPIENT" --output "$file.age" "$file" || die "age encryption failed"
    rm -f "$file"
    file="$file.age"
    name="$name.age"
  else
    log "warning: CTXFLOW_BACKUP_AGE_RECIPIENT is not set, the dump is stored unencrypted"
  fi
  size=$(wc -c <"$file")
  s3 cp --only-show-errors "$file" "$(s3_base)/$name" || die "upload failed"
  log "uploaded $(s3_base)/$name ($size bytes)"
  rm -f "$file"
  prune || die "retention failed (the new dump is uploaded)"
  if [ -n "${CTXFLOW_BACKUP_PING_URL:-}" ]; then
    wget -q -O /dev/null "$CTXFLOW_BACKUP_PING_URL" || log "warning: ping failed"
  fi
}

# The database whose dumps this run works on: CTXFLOW_BACKUP_SOURCE_DB, else PGDATABASE (the configured one).
source_db() {
  if [ -n "${CTXFLOW_BACKUP_SOURCE_DB:-}" ]; then
    echo "$CTXFLOW_BACKUP_SOURCE_DB"
  else
    echo "${PGDATABASE:?PGDATABASE (or CTXFLOW_BACKUP_SOURCE_DB) names the database whose backups to use}"
  fi
}

# Prints the object names of the dumps of one database (oldest first). Fails if S3 cannot be listed.
# Name: ctxflow-<db>-<UTC timestamp>.dump[.age]; the prefix match is literal, so another database under
# the same prefix is never selected (a database whose name ends in "-<something>" cannot match either: the
# 16-character timestamp must follow the prefix directly).
list_keys() {
  prefix="ctxflow-$1-"
  listing=$(s3 ls "$(s3_base)/") || return 1
  printf '%s\n' "$listing" | awk -v p="$prefix" '{ k = $4 }
    index(k, p) == 1 && substr(k, length(p) + 1) ~ /^[0-9]{8}T[0-9]{6}Z\.dump(\.age)?$/ { print k }' | sort
}

# Deletes dumps of the source database older than the retention. Never deletes the newest one.
# Returns non-zero when the listing or any deletion fails.
prune() {
  db=$(source_db)
  cutoff=$(date -u -d "@$(( $(date -u +%s) - RETENTION_DAYS * 86400 ))" +%Y%m%dT%H%M%SZ)
  keys=$(list_keys "$db") || { log "ERROR: cannot list $(s3_base)/ to prune" >&2; return 1; }
  [ -n "$keys" ] || return 0
  failed=0
  # Without the newest key (last line).
  printf '%s\n' "$keys" | sed '$d' >"$WORK/prune.keys"
  while read -r key; do
    kts=${key#"ctxflow-$db-"}
    kts=${kts%%.dump*}
    older=$(printf '%s\n%s\n' "$kts" "$cutoff" | sort | head -n 1)
    if [ "$older" = "$kts" ] && [ "$kts" != "$cutoff" ]; then
      if s3 rm --only-show-errors "$(s3_base)/$key"; then
        log "pruned $key"
      else
        log "ERROR: cannot delete $key" >&2
        failed=1
      fi
    fi
  done <"$WORK/prune.keys"
  return "$failed"
}

list_backups() {
  s3_setup
  list_keys "$(source_db)" || die "cannot list $(s3_base)/"
}

restore() {
  want="${1:?usage: restore <key|latest>}"
  s3_setup
  target="${CTXFLOW_RESTORE_DB:-ctxflow_restore}"
  if [ "$want" = latest ]; then
    keys=$(list_keys "$(source_db)") || die "cannot list $(s3_base)/"
    want=$(printf '%s\n' "$keys" | tail -n 1)
    [ -n "$want" ] || die "no backup of database $(source_db) found in $(s3_base)/"
  fi
  want=${want##*/}
  log "restoring $want into database $target"
  s3 cp --only-show-errors "$(s3_base)/$want" "$WORK/$want" || die "download failed"
  file="$WORK/$want"
  case "$want" in
    *.age)
      [ ! -t 0 ] || die "$want is encrypted: pass the age private key on stdin, e.g. docker compose run --rm --no-deps -T restore latest < backup.key"
      cat >"$WORK/identity"
      grep -q 'AGE-SECRET-KEY-' "$WORK/identity" || die "stdin holds no age private key"
      age --decrypt --identity "$WORK/identity" --output "${file%.age}" "$file" || die "decryption failed"
      file=${file%.age}
      ;;
  esac
  pg_restore --list "$file" >/dev/null || die "not a valid dump"

  exists=$(psql -Atc "select 1 from pg_database where datname = '$target'")
  if [ -z "$exists" ]; then
    psql -v ON_ERROR_STOP=1 -c "create database \"$target\"" || die "cannot create database $target"
  fi
  tables=$(psql -d "$target" -Atc "select count(*) from pg_tables where schemaname not in ('pg_catalog','information_schema')")
  [ "$tables" = 0 ] || die "database $target is not empty ($tables tables); drop it and its data first or pick another CTXFLOW_RESTORE_DB"

  # Roles are cluster-wide: create them (idempotent) and give the database to the owner, then load.
  # Also sets TEMPORARY on the database back to revoked (a dump holds no database privileges).
  PGDATABASE="$target" CTXFLOW_DB="$target" ctxflow bootstrap-roles || die "bootstrap-roles failed"
  # ALTER FUNCTION ... OWNER TO needs CREATE on the schema for the new owner (a superuser skips the check).
  psql -d "$target" -v ON_ERROR_STOP=1 -qc "GRANT CREATE ON SCHEMA public TO ctxflow_key_resolver, ctxflow_chain_scanner, ctxflow_purger" || die "cannot prepare the schema"
  pg_restore --single-transaction --exit-on-error --no-password --dbname "$target" "$file" || die "pg_restore failed"
  psql -d "$target" -v ON_ERROR_STOP=1 -qc "REVOKE CREATE ON SCHEMA public FROM ctxflow_key_resolver, ctxflow_chain_scanner, ctxflow_purger" || die "cannot clean up the schema"
  # A restored database has no planner statistics: without this the first queries can pick bad plans until autovacuum runs.
  # As the owner role, like `ctxflow migrate`: a non-superuser admin would skip the tables it does not own, without an error.
  PGUSER=ctxflow PGPASSWORD="${CTXFLOW_OWNER_PASSWORD:-}" psql -d "$target" -qc "ANALYZE" || log "WARNING: ANALYZE failed; run it by hand"
  log "restored into $target"
}

seconds_until_next_run() {
  now=$(date -u +%H:%M:%S)
  h=${now%%:*}; rest=${now#*:}; m=${rest%%:*}; s=${rest#*:}
  cur=$(( ${h#0} * 3600 + ${m#0} * 60 + ${s#0} ))
  wait=$(( HOUR * 3600 - cur ))
  [ "$wait" -gt 0 ] || wait=$(( wait + 86400 ))
  echo "$wait"
}

daemon() {
  s3_setup
  log "daemon started: daily at ${HOUR}:00 UTC, retention ${RETENTION_DAYS} days, bucket $CTXFLOW_BACKUP_S3_BUCKET"
  while :; do
    sleep "$(seconds_until_next_run)"
    # A failure must not stop the loop: log it (the line says ERROR) and retry later.
    until ( trap 'rm -rf "$WORK/attempt"' EXIT; backup_once ); do
      log "ERROR: backup failed, retrying in ${RETRY_SECONDS}s" >&2
      sleep "$RETRY_SECONDS"
    done
  done
}

cmd="${1:-daemon}"
[ "$#" -gt 0 ] && shift
case "$cmd" in
  daemon) daemon ;;
  now) backup_once ;;
  list) list_backups ;;
  restore) restore "$@" ;;
  *) exec "$cmd" "$@" ;;
esac
