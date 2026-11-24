#!/bin/sh
# ctxflow backup and restore. Runs in the backup image (pg tools, aws-cli, age).
#   daemon               one backup a day at CTXFLOW_BACKUP_HOUR_UTC (default command)
#   now                  one backup now, then prune old ones
#   list                 list the backups in the bucket
#   restore <key|latest> restore a backup into an EMPTY database (CTXFLOW_RESTORE_DB, default ctxflow_restore)
# The dump runs as CTXFLOW_ADMIN_URL: the owner role has FORCE ROW LEVEL SECURITY and no BYPASSRLS, so a
# dump as the owner would fail or (with --enable-row-security) silently drop rows. A superuser or BYPASSRLS
# role reads every row; `check_admin` refuses any other role.
set -eu

: "${CTXFLOW_ADMIN_URL:?CTXFLOW_ADMIN_URL is required}"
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

# The URL of the same server with another database name.
url_for_db() { echo "$CTXFLOW_ADMIN_URL" | sed "s#^\([a-z]*://[^/]*/\)[^?]*#\1$1#"; }

check_admin() {
  ok=$(psql "$CTXFLOW_ADMIN_URL" -Atc "select rolsuper or rolbypassrls from pg_roles where rolname = current_user")
  [ "$ok" = "t" ] || die "the admin role must be a superuser or have BYPASSRLS: a dump as any other role would omit rows protected by row-level security"
}

backup_once() {
  s3_setup
  check_admin
  db=$(psql "$CTXFLOW_ADMIN_URL" -Atc "select current_database()")
  ts=$(date -u +%Y%m%dT%H%M%SZ)
  name="ctxflow-$db-$ts.dump"
  file="$WORK/$name"
  log "dumping $db"
  pg_dump --format=custom --no-password --dbname "$CTXFLOW_ADMIN_URL" --file "$file" || die "pg_dump failed"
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
  prune
  if [ -n "${CTXFLOW_BACKUP_PING_URL:-}" ]; then
    wget -q -O /dev/null "$CTXFLOW_BACKUP_PING_URL" || log "warning: ping failed"
  fi
}

# Deletes dumps whose timestamp (in the name) is older than the retention. Never deletes the newest one.
prune() {
  cutoff=$(date -u -d "@$(( $(date -u +%s) - RETENTION_DAYS * 86400 ))" +%Y%m%dT%H%M%SZ)
  s3 ls "$(s3_base)/" | awk '{print $4}' | grep '^ctxflow-.*\.dump' | sort | sed '$d' |
    while read -r key; do
      kts=$(echo "$key" | sed 's/^ctxflow-.*-\([0-9]\{8\}T[0-9]\{6\}Z\)\.dump.*$/\1/')
      older=$(printf '%s\n%s\n' "$kts" "$cutoff" | sort | head -n 1)
      if [ "$older" = "$kts" ] && [ "$kts" != "$cutoff" ]; then
        s3 rm --only-show-errors "$(s3_base)/$key" && log "pruned $key"
      fi
    done
}

list_backups() {
  s3_setup
  s3 ls "$(s3_base)/" | grep 'ctxflow-.*\.dump' || true
}

restore() {
  want="${1:?usage: restore <key|latest>}"
  s3_setup
  target="${CTXFLOW_RESTORE_DB:-ctxflow_restore}"
  if [ "$want" = latest ]; then
    want=$(s3 ls "$(s3_base)/" | awk '{print $4}' | grep '^ctxflow-.*\.dump' | sort | tail -n 1)
    [ -n "$want" ] || die "no backup found in $(s3_base)/"
  fi
  want=${want##*/}
  log "restoring $want into database $target"
  s3 cp --only-show-errors "$(s3_base)/$want" "$WORK/$want" || die "download failed"
  file="$WORK/$want"
  case "$want" in
    *.age)
      [ -n "${CTXFLOW_BACKUP_AGE_IDENTITY:-}" ] || die "$want is encrypted: set CTXFLOW_BACKUP_AGE_IDENTITY (the private key)"
      printf '%s\n' "$CTXFLOW_BACKUP_AGE_IDENTITY" >"$WORK/identity"
      age --decrypt --identity "$WORK/identity" --output "${file%.age}" "$file" || die "decryption failed"
      file=${file%.age}
      ;;
  esac
  pg_restore --list "$file" >/dev/null || die "not a valid dump"

  target_url=$(url_for_db "$target")
  exists=$(psql "$CTXFLOW_ADMIN_URL" -Atc "select 1 from pg_database where datname = '$target'")
  if [ -z "$exists" ]; then
    psql "$CTXFLOW_ADMIN_URL" -v ON_ERROR_STOP=1 -c "create database \"$target\"" || die "cannot create database $target"
  fi
  tables=$(psql "$target_url" -Atc "select count(*) from pg_tables where schemaname not in ('pg_catalog','information_schema')")
  [ "$tables" = 0 ] || die "database $target is not empty ($tables tables); drop it and its data first or pick another CTXFLOW_RESTORE_DB"

  # Roles are cluster-wide: create them (idempotent) and give the database to the owner, then load.
  CTXFLOW_ADMIN_URL="$target_url" CTXFLOW_DB="$target" sh /opt/01-roles.sh || die "bootstrap-roles failed"
  pg_restore --exit-on-error --no-password --dbname "$target_url" "$file" || die "pg_restore failed"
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
    until ( backup_once ); do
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
