# Deploy ctxflow

A provider-neutral stack for one server: Caddy (automatic TLS) -> core -> Postgres, a daily backup to S3-compatible storage, and a restore command. Only Caddy publishes ports (80 and 443).

```
internet -> caddy :80/:443 -> core :3000 -> postgres :5432   (internal network only)
                                 backup (cron loop) -> S3
one-shot, before core: bootstrap-roles -> migrate
```

## Requirements

- **Server**: Linux with Docker Engine 24+ and the compose plugin 2.20+ (`docker compose version`). amd64 or arm64 (the image is multi-arch). Start with 2 vCPU, 4 GB RAM and 40 GB of disk; the database grows with the traces.
- **Ports**: 80 and 443 (TCP, and 443 UDP for HTTP/3) open to the internet. Port 80 is needed for the certificate challenge and the redirect to HTTPS. Nothing else is published.
- **DNS**: an `A` (and `AAAA` if you have IPv6) record of `CTXFLOW_DOMAIN` (default `app.ctxflow.sh`) pointing to the server, before the first start. Without it Caddy cannot get a certificate (it retries and logs the error).
- **SMTP**: sign-in links and invitations go by email. The server refuses to start without `CTXFLOW_SMTP_URL` + `CTXFLOW_MAIL_FROM` (or `CTXFLOW_MAIL_TRANSPORT=log`, for a trial only: anyone with log access can sign in).
- **Backup storage**: an S3-compatible bucket and an access key that can read, write and delete in it. Prefer a different provider or region than the server.
- **External Postgres only**: PostgreSQL 15+ (17 recommended) and an admin user that can create `BYPASSRLS` roles (see below).

## First deploy

```sh
git clone <the ctxflow-core repository> && cd ctxflow-core/deploy
cp .env.example .env && chmod 600 .env
```

1. Edit `.env`. Set `CTXFLOW_VERSION` (a release tag, for example `0.1.0`) and the SMTP settings. Generate each secret and paste it:

   ```sh
   openssl rand -hex 24      # CTXFLOW_DB_ADMIN_PASSWORD, CTXFLOW_OWNER_PASSWORD, CTXFLOW_APP_PASSWORD (URL-safe)
   openssl rand -base64 32   # BETTER_AUTH_SECRET
   ```

   For encrypted backups make a key pair on **your own machine** (not on the server): `age-keygen -o backup.key`. Put the public key (`age1...`) in `CTXFLOW_BACKUP_AGE_RECIPIENT` and keep `backup.key` in a password manager.

2. Start it:

   ```sh
   docker compose up -d --wait
   ```

   The order is enforced: Postgres healthy, `bootstrap-roles` (creates the four roles, once and safe to repeat), `migrate` (as the owner role), then `core` (healthy when `/api/health` answers), then Caddy. Both one-shot services must exit with code 0.

3. Check: `curl https://app.ctxflow.sh/api/health` gives `{"status":"ok","db":"ok",...}`. Open the site, sign in with your email, create the organization, a project and an API key (see the core `docs/onboarding.md`).
4. Test one backup now (see Backups): `docker compose run --rm backup now`.

To build the image from this checkout instead of pulling it (a local trial, or before the first release exists), use `docker compose up -d --build`; the image gets the tag `CTXFLOW_VERSION`.

For a trial without a public domain, set `CTXFLOW_DOMAIN=localhost` (or a LAN name) and add `tls internal` inside the site block of a copy of the `Caddyfile`, selected with `CTXFLOW_CADDYFILE`. Browsers warn about the internal CA. Magic links use `https://$CTXFLOW_DOMAIN` (no port): use the standard ports 80/443 for such a trial.

## External (managed) Postgres

1. Create an empty database (`ctxflow`) on the managed server.
2. In `.env`: remove `internal-db` from `COMPOSE_PROFILES` (keep `backup`), set `CTXFLOW_DB_HOST`, `CTXFLOW_DB_PORT`, `CTXFLOW_DB_NAME`, `CTXFLOW_DB_SSLMODE=require` (or `verify-full`), `CTXFLOW_DB_ADMIN_USER` and `CTXFLOW_DB_ADMIN_PASSWORD`.
3. `docker compose up -d --wait`. The stack skips the `postgres` service and uses your server.

**Why the admin needs more than a normal user.** The database has four roles (see the core README, "Database roles"). Two of them, `ctxflow_key_resolver` and `ctxflow_chain_scanner`, are `NOLOGIN BYPASSRLS` and own one SQL function each (the API key lookup before the tenant is known, and the normalizer sweep). PostgreSQL lets only a superuser create a `BYPASSRLS` role; `CREATEROLE` is not enough. `bootstrap-roles` runs as the admin and stops with a message if it cannot. The same admin takes the backups: a dump must read every row, and the owner role is subject to row-level security. So the admin must be a superuser or have `BYPASSRLS`.

If your provider gives no superuser (many managed services), ask the provider whether a role can get `BYPASSRLS`. If it cannot, the product does not run on that service: pick another provider or the internal Postgres. Passwords in the database settings must be URL-safe (hex), because they are put into connection URLs.

## Upgrade

1. Read the release notes (`CHANGELOG.md`). Take a backup: `docker compose run --rm backup now`.
2. Set the new `CTXFLOW_VERSION` in `.env`.
3. `docker compose pull && docker compose up -d --wait`.

`up` runs `bootstrap-roles` and `migrate` again before it replaces `core`, so migrations apply first and the server restarts after. Migrations only move forward: to go back, restore the backup of step 1 with the old version. Check `/api/health`. Downtime is the time of the core restart (seconds) plus any slow migration.

## Backups

The `backup` service (profile `backup`, on by default in `.env.example`) runs `pg_dump` once a day at `CTXFLOW_BACKUP_HOUR_UTC` and uploads it to `s3://<bucket>/<prefix>/ctxflow-<db>-<UTC timestamp>.dump[.age]`. A dump that does not read back (`pg_restore --list`) is not uploaded. Dumps older than `CTXFLOW_BACKUP_RETENTION_DAYS` (default 14) are deleted after each backup; the newest one is never deleted. If a backup fails, the log says `ERROR` and it retries every hour. Set `CTXFLOW_BACKUP_PING_URL` to a dead-man's-switch monitor (it is called after each success) to learn when backups stop.

**Which role dumps.** The tables use `FORCE ROW LEVEL SECURITY` and the owner role is not `BYPASSRLS`. Measured: `pg_dump` as the owner fails (`query would be affected by row-level security policy`), and with `--enable-row-security` it succeeds but writes tables such as `api_key` **empty**, with no error. So the backup connects as the admin (`CTXFLOW_DB_ADMIN_USER`, a superuser or `BYPASSRLS`), which reads every row. The script refuses to run with a role that is neither. Format: custom (`-Fc`, compressed), restored with `pg_restore`.

**Encryption.** If `CTXFLOW_BACKUP_AGE_RECIPIENT` is set the dump is encrypted with [age](https://age-encryption.org) before it leaves the server (a public key: the server cannot decrypt old backups). Without it, the dump is stored unencrypted and the log warns. Trace content is not sent to ctxflow by default (custody), but the database holds API key hashes, emails and metadata: encrypt.

```sh
docker compose run --rm backup list                  # backups in the bucket
docker compose run --rm backup now                   # one backup now
docker compose logs -f backup
```

### Restore

`restore` loads a dump into an **empty** database, then creates the roles and gives the database to the owner role (it runs the same script as `bootstrap-roles`). It refuses a database that already has tables, so always pass `--no-deps`: without it compose runs `migrate` first and the database is no longer empty.

Drill (do it once before you need it, and after each major change). It restores next to production, in the database `ctxflow_restore`:

```sh
export CTXFLOW_BACKUP_AGE_IDENTITY="$(cat backup.key)"   # only if the backups are encrypted
docker compose run --rm --no-deps -e CTXFLOW_BACKUP_AGE_IDENTITY backup restore latest   # or an object name from `list`
# compare the row counts of the main tables with production
for db in ctxflow ctxflow_restore; do
  docker compose exec postgres psql -U postgres -d $db -Atc \
    "select 'org',count(*) from organization union all select 'api_key',count(*) from api_key
     union all select 'evidence_event',count(*) from evidence_event union all select 'turn',count(*) from turn"
done
docker compose exec postgres psql -U postgres -c 'drop database ctxflow_restore'   # clean up
```

Disaster recovery on a new server: do First deploy up to the `.env`, with the same passwords and secrets. Start only the database (`docker compose up -d --wait postgres`; for an external Postgres create the empty `ctxflow` database), then `CTXFLOW_RESTORE_DB=ctxflow docker compose run --rm --no-deps -e CTXFLOW_RESTORE_DB -e CTXFLOW_BACKUP_AGE_IDENTITY backup restore latest`, then `docker compose up -d --wait`. The empty `ctxflow` database that the Postgres container creates is accepted. Restored data keeps working only with the same `BETTER_AUTH_SECRET` (else users sign in again) and the same `CTXFLOW_ADAPTER_SIGNING_KEY`.

## Rotate secrets

| Secret                                           | Effect of changing it                                                                                                                                                                                                                                        | How                                                                                                      |
| ------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------- |
| `BETTER_AUTH_SECRET`                             | Every session and pending magic link is invalid: all users sign in again. Nothing else breaks.                                                                                                                                                               | Edit `.env`, `docker compose up -d core`.                                                                |
| `CTXFLOW_ADAPTER_SIGNING_KEY`                    | New adapter versions are signed with the new key; workers that pinned the old public key reject them until they trust the new one. Keep one key for the life of the deployment unless it leaked.                                                             | Edit `.env`, `docker compose up -d core`, then update the workers.                                       |
| `CTXFLOW_APP_PASSWORD`, `CTXFLOW_OWNER_PASSWORD` | `bootstrap-roles` sets the new passwords in the database; `core` restarts with the new URL. Short outage.                                                                                                                                                    | Edit `.env`, `docker compose up -d --wait` (it runs `bootstrap-roles`, `migrate`, then restarts `core`). |
| `CTXFLOW_DB_ADMIN_PASSWORD`                      | Internal Postgres: the container only reads it on the first start, so change it in the database first (`ALTER ROLE postgres PASSWORD '...'`), then in `.env`. External: change it at the provider, then in `.env`. Used by `bootstrap-roles` and the backup. | `docker compose up -d --wait`.                                                                           |
| S3 keys                                          | Backups fail until `.env` has the new key.                                                                                                                                                                                                                   | Edit `.env`, `docker compose up -d backup`, run `backup now`.                                            |
| API keys (ingestion)                             | Revoke in the UI (project page) and create a new one; the collectors need the new key.                                                                                                                                                                       | UI.                                                                                                      |
| `age` key pair                                   | Old backups need the old private key. Keep it until they expire.                                                                                                                                                                                             | New recipient in `.env`, `docker compose up -d backup`.                                                  |

## Logs and monitoring

- Logs: `docker compose logs -f core` (the app; magic links appear here only with `CTXFLOW_MAIL_TRANSPORT=log`), `caddy` (JSON access log and certificate events), `backup`, `postgres`. Docker keeps 5 files of 10 MB per service (`json-file` driver); ship them to a log service if you need more history.
- Uptime monitor: probe `https://<domain>/api/health` (HTTP 200 when the database answers, 503 when not). An ingest check endpoint is documented in the core README; use it to learn when data stops arriving.
- Disk: watch the free space of the Docker volume (`pgdata`), and the backup bucket size.
- Containers: `docker compose ps` shows the health of `core` and `postgres`; `restart: unless-stopped` brings them back after a reboot (Docker must start at boot: `systemctl enable docker`).

## Files

| File                 | Purpose                                                                                             |
| -------------------- | --------------------------------------------------------------------------------------------------- |
| `docker-compose.yml` | The stack (profiles `internal-db` and `backup`)                                                     |
| `Caddyfile`          | TLS, HTTP to HTTPS, headers, 8 MB body limit (OTLP is capped at 5 MB by the core), client IP header |
| `.env.example`       | Every variable, with comments                                                                       |
| `backup/`            | Image (`postgres:17-alpine` + aws-cli + age) and `backup.sh` (`daemon`, `now`, `list`, `restore`)   |

Another Postgres major than 17 in an external server: build the backup image with the same or a newer major (`PG_MAJOR` build argument in `backup/Dockerfile`).
