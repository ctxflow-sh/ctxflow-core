# Deploy ctxflow

A provider-neutral stack for one server: Caddy (automatic TLS) -> core -> Postgres, a daily backup to S3-compatible storage, and a restore command. Only Caddy publishes ports (80 and 443). Without Docker (one binary and a PostgreSQL): [binary.md](binary.md). On Kubernetes, with an external PostgreSQL: the [Helm chart](helm/ctxflow/README.md).

This is the ctxflow side only. Your users install nothing else in their network to send data: the ctxflow SDK in their agent and ingestion sends straight to this server, and the ctxflow collector is optional (third-party instrumentation). There is no worker or observer to run: ctxflow never connects to their index or document store.

```
internet -> caddy :80/:443 -> core :3000 -> postgres :5432   (internal network only)
                                 backup (loop) -> S3
one-shot, before core: bootstrap-roles (core migrates at its start)
```

## Requirements

- **Server**: Linux with Docker Engine 24+ and the compose plugin 2.20+ (`docker compose version`). amd64 or arm64 (the image is multi-arch). Start with 2 vCPU, 4 GB RAM and 40 GB of disk; the database grows with the traces.
- **Ports**: 80 and 443 (TCP, and 443 UDP for HTTP/3) open to the internet. Port 80 is needed for the certificate challenge and the redirect to HTTPS. Nothing else is published.
- **DNS**: an `A` (and `AAAA` if you have IPv6) record of `CTXFLOW_DOMAIN` (required, no default; for example `ctxflow.example.com`) pointing to the server, before the first start. In `direct` mode (the default) Caddy needs it to get a certificate (without it Caddy retries and logs the error). If your DNS is on Cloudflare: see "DNS and TLS on Cloudflare".
- **SMTP**: sign-in links and invitations go by email. With mail configured, people can also sign in with an email link (the default of `CTXFLOW_AUTH_METHODS`); with `CTXFLOW_AUTH_METHODS` listing `magic-link` the server refuses to start without `CTXFLOW_SMTP_URL` + `CTXFLOW_MAIL_FROM` (or `CTXFLOW_MAIL_TRANSPORT=log`, for a trial only: anyone with log access can sign in). Without mail, password sign-in is the only email method, and invitations are created but not sent: the members page shows each invitation link, to copy and send by hand (a new person creates their account from the link).
- **Outbound HTTPS** to `hub.ctxflow.sh`, optional: `core` asks for newer list prices of the models once a week while it has traffic, and sends no customer data. `CTXFLOW_PRICE_LIST_REFRESH_DAYS=0` turns it off and the list of the image is used; details in [the configuration reference](https://github.com/ctxflow-sh/ctxflow-core/blob/main/docs/configuration.md#list-prices).
- **Backup storage**: an S3-compatible bucket and an access key that can read, write and delete in it. Prefer a different provider or region than the server.
- **External Postgres only**: PostgreSQL 16+ (17 recommended) and an admin user that is a superuser, or (non-superuser, as the admin role of many managed providers) has `CREATEROLE` and `BYPASSRLS`, plus `CREATEDB` to hand the database over to `ctxflow` (see below). The `btree_gin` extension (part of PostgreSQL contrib) must be available: the migrations create it.
- **Outbound HTTPS** to `hub.ctxflow.sh`: once a day the server checks whether its version is outdated or has a security advisory. You can turn it off with `CTXFLOW_VERSION_CHECK=off`: see [Version check](https://github.com/ctxflow-sh/ctxflow-core/blob/main/docs/configuration.md#version-check).

## First deploy

You can take the kit from the asset `ctxflow-deploy_<version>.tar.gz` of the [release](https://github.com/ctxflow-sh/ctxflow-core/releases) instead of a clone: `tar xzf` it (it makes the folder `ctxflow-deploy/`), `cd ctxflow-deploy` and continue at `cp .env.example .env`. The compose project is named `ctxflow` (volumes `ctxflow_pgdata`, `ctxflow_caddy_data`) whatever the folder is called.

```sh
git clone <the ctxflow-core repository> && cd ctxflow-core
git checkout vX.Y.Z        # the release tag you deploy: the kit and the image must be the same version
cd deploy && cp .env.example .env && chmod 600 .env
```

1. Edit `.env`. Set `CTXFLOW_VERSION` (the tag without the `v`, for example `X.Y.Z`) and the SMTP settings. Generate each secret and paste it:

   ```sh
   openssl rand -hex 24      # CTXFLOW_DB_ADMIN_PASSWORD, CTXFLOW_OWNER_PASSWORD, CTXFLOW_APP_PASSWORD (URL-safe)
   openssl rand -base64 32   # CTXFLOW_AUTH_SECRET
   ```

   For encrypted backups make a key pair on **your own machine** (not on the server): `age-keygen -o backup.key`. Put the public key (`age1...`) in `CTXFLOW_BACKUP_AGE_RECIPIENT`. Keep `backup.key` in a password manager and **never copy it to the server**; you pipe it into `restore` from your own machine when you need it.
   Set `CTXFLOW_INGEST_STALE_HOURS` (24 in the example) so that the ingest monitor works (see Logs and monitoring).

2. Start it:

   ```sh
   docker compose build backup && docker compose up -d --wait
   ```

   If the image package on GHCR is private, run `docker login ghcr.io` first (a token with `read:packages`).

   The order is enforced: Postgres healthy, `bootstrap-roles` (creates the five roles, once and safe to repeat), then `core` (applies the pending migrations as the owner role, then starts the server; healthy when `/api/v1/health` answers), then Caddy. `bootstrap-roles` must exit with code 0. This is the default `CTXFLOW_UPGRADE_MODE=auto` (see `.env.example`); with `schema-manual` or `manual` `core` does not migrate: run `docker compose run --rm --no-deps core migrate` first.

3. Check: `curl https://<CTXFLOW_DOMAIN>/api/v1/health` gives `{"status":"ok","db":"ok",...}`. Open the site. With password sign-in on a new instance it opens the setup page: create the first administrator with an email from `CTXFLOW_INSTANCE_ADMINS`. Otherwise sign in with your email. Then create the organization, a project and an API key (see the core `docs/onboarding.md`).
4. Test one backup now (see Backups): `docker compose run --rm --no-deps backup now`.

To build the image from a git clone instead of pulling it (a local trial), add the build file (`docker-compose.build.yml` is not in the release kit: it builds from the repository, so it works only from a clone): `docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build`; the image gets the tag `CTXFLOW_VERSION`. The `backup` and `restore` images copy the `ctxflow` binary from the core image of that tag, so build `core` first: `docker compose -f docker-compose.yml -f docker-compose.build.yml build core`, then `docker compose build backup`.

For a trial on your own machine, use the local compose file instead (see "Local trial" below). `CTXFLOW_DOMAIN=localhost` also works with this kit, but Caddy then uses its own internal CA and browsers warn.

## Local trial

[`local/compose.yaml`](local/compose.yaml) runs Postgres and the core on your machine: no Caddy, no domain, no backups. The server listens on `127.0.0.1` only (port 3000, or `CTXFLOW_PORT`); Postgres is not published. Use it to try ctxflow or to develop against it, not for a server.

```sh
cd deploy/local
[ -e .env ] || (umask 077; cat > .env <<EOF
CTXFLOW_DB_ADMIN_PASSWORD=$(openssl rand -hex 24)
CTXFLOW_OWNER_PASSWORD=$(openssl rand -hex 24)
CTXFLOW_APP_PASSWORD=$(openssl rand -hex 24)
CTXFLOW_AUTH_SECRET=$(openssl rand -base64 32)
EOF
)
docker compose up -d --wait
[ -e setup.json ] || (umask 077; docker compose run --rm core setup --sample --json > setup.json)
```

`setup` creates the first admin (the email is `CTXFLOW_ADMIN_EMAIL` from `.env`, default `admin@ctxflow.local`, and a generated password, unless you pass `--email` and `--password`), an organization, a project with its `dev`, `staging` and `prod` environments, an ingest key for `dev`, a viewer service key for the MCP server and, with `--sample`, a week of sample traces in `dev`. `setup.json` holds the password and both keys, which are shown once: keep it private, never commit it and never overwrite it (the guards above skip a step whose file exists; if `setup` fails half way, keep the file, it lists what was created). If `setup.json` has no `admin` (only `error` and `code`; check with `jq -e .admin.id setup.json`), nothing was created: delete it, fix the cause and run the step again. The commands are for sh, bash and zsh, not fish. Likewise do not create `.env` again while the `ctxflow-local_pgdata` volume exists: the volume keeps the passwords of its `.env`. Open `http://localhost:3000` and sign in. `CTXFLOW_IMAGE` sets the image (default: the `main` tag of `ghcr.io/ctxflow-sh/ctxflow-core`). `docker compose down -v` removes the stack and its data; delete `.env` and `setup.json` then. A step-by-step guide is on the docs site: [Run ctxflow locally](https://docs.ctxflow.sh/getting-started/run-locally/).

## External (managed) Postgres

1. Create an empty database (`ctxflow`) on the managed server.
2. In `.env`: remove `internal-db` from `COMPOSE_PROFILES` (keep `backup`), set `CTXFLOW_DB_HOST`, `CTXFLOW_DB_PORT`, `CTXFLOW_DB_NAME`, `CTXFLOW_DB_SSLMODE=require` (see "TLS to the database"), `CTXFLOW_DB_ADMIN_USER` and `CTXFLOW_DB_ADMIN_PASSWORD`.
3. `docker compose up -d --wait`. The stack skips the `postgres` service and uses your server.

**Why the admin needs more than a normal user.** The database has five roles (see [Database roles](https://github.com/ctxflow-sh/ctxflow-core/blob/main/docs/internals.md#database-roles)). Three of them, `ctxflow_key_resolver`, `ctxflow_chain_scanner` and `ctxflow_purger`, are `NOLOGIN BYPASSRLS` and own SQL functions (the API key lookup before the tenant is known, the chain scan of the span rebuild, the ingest health check `ctxflow_last_ingest()`, and the purge of deleted data). Only a superuser, or (PostgreSQL 16+) a role that has `CREATEROLE` **and** `BYPASSRLS` itself, can create a `BYPASSRLS` role. A non-superuser can only change an attribute it has itself, so it also needs `CREATEDB` to change the owner of the database to `ctxflow` (not needed when `ctxflow` owns it already) and to remove `CREATEDB` from a role, and `REPLICATION` to remove `REPLICATION` from a role; it can never change `SUPERUSER`. `bootstrap-roles` runs as the admin in one transaction, checks all this first and stops with a message, before any change, if the admin cannot do it. At the end the five roles are `NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION` and the owner is a member of the three function owners with `INHERIT` false, `SET` true and `ADMIN` false (a grant with `ADMIN` or `INHERIT` made by another role cannot be revoked by a non-superuser: the command says so). For a non-superuser admin it also grants itself `SET` (and `INHERIT` on the owner role `ctxflow`) so it can hand the database over and read every table for the backup. The same admin takes the backups: a dump must read every row, and the owner role is subject to row-level security. Tested on PostgreSQL 18 with a non-superuser `CREATEROLE BYPASSRLS` admin: `bootstrap-roles` twice, `migrate`, backup and restore all work.

**TLS to the database.** `require` encrypts the link but does not check the server certificate. `verify-full` checks it and needs the CA, and the two client libraries find it in different ways: the core and `migrate` (Go, pgx) use the system CA store of the container (a provider with a public CA works as is; a private CA needs `PGSSLROOTCERT=<file>`, which pgx reads like libpq), and `psql`/`pg_dump` (libpq) need `PGSSLROOTCERT=system` (libpq 16+, which the images have) or `PGSSLROOTCERT=<file>`; without it libpq refuses to connect. So with `CTXFLOW_DB_SSLMODE=verify-full` add a `docker-compose.override.yml` (compose loads it by itself):

```yaml
x-ca: &ca
  PGSSLROOTCERT: system # public CA. Private CA: /certs/db-ca.pem, plus the volume below
services:
  bootstrap-roles: { environment: *ca }
  backup: { environment: *ca }
  restore: { environment: *ca }
  core:
    { environment: *ca } # private CA only: PGSSLROOTCERT: /certs/db-ca.pem and
    #   volumes: ["./db-ca.pem:/certs/db-ca.pem:ro"] on core, bootstrap-roles, backup and restore
```

If you do not need `verify-full`, use `require`.

### Managed PostgreSQL

Generic guidance for a managed PostgreSQL service (check your provider's documentation for the exact names). Settings that differ from the internal Postgres:

- Create the database `ctxflow` on the service. In `.env`: `CTXFLOW_DB_NAME=ctxflow`, `CTXFLOW_DB_ADMIN_USER=<the provider's admin role>`, `CTXFLOW_DB_ADMIN_PASSWORD=<its password>`, `CTXFLOW_DB_HOST=<the direct endpoint host>`, `CTXFLOW_DB_SSLMODE=require`, remove `internal-db` from `COMPOSE_PROFILES`.
- **Use the direct endpoint** (not the pooled one; many providers mark the pooled host, for example with a `-pooler` suffix) for `bootstrap-roles`, the migrations (`CTXFLOW_DATABASE_MIGRATION_URL`) and the backup: they run DDL and `pg_dump`, which need a session connection. That is `CTXFLOW_DB_HOST`. The core uses the same host by default, and that is the recommended setup.
- The core may use the pooled endpoint (`CTXFLOW_DB_APP_HOST=<pooled host>`) if you need many connections. The core only uses transaction-scoped state (`set_config(..., true)`, `pg_advisory_xact_lock`), which is fine behind a transaction pooler, and its driver (pgx) runs in a mode that does not need named prepared statements (see [`go/internal/platform/db/README.md`](../go/internal/platform/db/README.md), "Pool and PgBouncer"). This was **not** tested against any provider's pooler, so leave `CTXFLOW_DB_APP_HOST` empty unless you test it.
- An admin role that is not a superuser but has `CREATEROLE`, `CREATEDB` and `BYPASSRLS` is enough (see above). `sslmode=require` works with libpq and with pgx.
- `pg_dump` must be at least the server's major version (for a PostgreSQL 18 server, set `CTXFLOW_PG_VERSION=18` in `.env` and run `docker compose build backup`; the setting is also a build argument of `backup/Dockerfile`).
- If your provider offers point-in-time restore, it is a good primary safety net (restore to a time before a bad upgrade). The daily dumps to S3 are the second copy that does not depend on the provider, and they are how you move to another provider.
- If the provider scales the compute to zero, the first request after idle can be slow. Set the idle time to a value you accept, or disable it for production.

If your provider gives no superuser (many managed services), ask the provider whether a role can get `CREATEROLE`, `BYPASSRLS` and `CREATEDB`. If it cannot, the product does not run on that service: pick another provider or the internal Postgres. Passwords in the database settings must be URL-safe (hex), because they are put into connection URLs.

## DNS and TLS on Cloudflare

One variable, `CTXFLOW_EDGE_MODE` in `.env`, picks how the public name reaches the server. Both modes use the same stack; only the Caddyfile changes (`Caddyfile.direct` or `Caddyfile.cloudflare`). After you change the mode, run `docker compose up -d caddy`.

### `direct` (grey cloud, DNS only)

1. Cloudflare dashboard, the zone of your domain (for example `example.com`), **DNS > Records**: add an `A` record, name `ctxflow` (for `ctxflow.example.com`), the server IPv4, **Proxy status: DNS only** (grey cloud). Add an `AAAA` record the same way if the server has IPv6.
2. `CTXFLOW_EDGE_MODE=direct`. Caddy gets a Let's Encrypt certificate for `CTXFLOW_DOMAIN` by itself (ports 80 and 443 must be open to the internet) and sets the client address from the TCP connection (`X-Real-IP`).

### `cloudflare` (orange cloud, proxied)

Cloudflare terminates the public TLS (and gives DDoS protection and HTTP/3 to the clients); it connects to the server over HTTPS, which Caddy serves with a **Cloudflare Origin Certificate** (valid only for Cloudflare, so browsers never see it).

1. **DNS > Records**: the `A`/`AAAA` record of `ctxflow` (for `ctxflow.example.com`), with **Proxy status: Proxied** (orange cloud).
2. **SSL/TLS > Overview**: encryption mode **Full (strict)**. Never "Flexible": Cloudflare would talk plain HTTP to the server and Caddy would redirect without end. **SSL/TLS > Edge Certificates**: turn on **Always Use HTTPS**.
3. **SSL/TLS > Origin Server > Create Certificate**: let Cloudflare generate the key (RSA or ECDSA), hostname `ctxflow.example.com` (your `CTXFLOW_DOMAIN`), validity as you wish. Save the certificate as `deploy/origin/origin.pem` and the private key as `deploy/origin/origin.key` on the server (`chmod 600 origin/origin.key`). The folder `origin/` is git-ignored: **never commit the key**. Cloudflare shows the key once.
4. `CTXFLOW_EDGE_MODE=cloudflare`, then `docker compose up -d --wait`.

How the client address stays safe. Caddy trusts a client-address header only when the TCP peer is a Cloudflare address (`trusted_proxies static <ranges>`, in `cloudflare-ips.caddy`). From such a peer it takes `CF-Connecting-IP` (Cloudflare always sets it and replaces any client value). From any other peer it ignores that header and uses the TCP address, so a direct hit to the server cannot spoof an address. Both cases were tested: a request with `CF-Connecting-IP` from an untrusted peer is not believed. The core gets the address in `X-Real-IP` for its rate limits.

The list of ranges is `cloudflare-ips.caddy`, generated from <https://www.cloudflare.com/ips-v4> and <https://www.cloudflare.com/ips-v6>. Cloudflare changes it rarely. To refresh: `sh cloudflare-ips.sh && docker compose restart caddy` (check the diff in git). If a range is missing, the safe failure is that requests from it count as direct: they share the rate-limit bucket of that Cloudflare address.

Recommended: close the origin to everyone but Cloudflare. In your provider firewall or security group, allow TCP 443 (and 80 for the HTTP redirect) **only from the Cloudflare ranges**, plus SSH from your address. Do not rely on `ufw` alone: Docker publishes ports around it (use the provider firewall or the `DOCKER-USER` chain). UDP 443 can stay closed in this mode: Cloudflare does not use HTTP/3 to the origin.

Limits to know in `cloudflare` mode:

- Request body: Cloudflare allows 100 MB on the Free and Pro plans; the stack allows 8 MB at Caddy and 5 MB in the core (OTLP batches are far smaller), so Cloudflare is not the limit. A body over 8 MB gets `413` from Caddy.
- Timeout: Cloudflare cuts a request after 100 seconds without a response (`524`). Ingest answers in milliseconds.
- OTLP over HTTP works through the proxy (tested through Caddy in this mode: `POST /v1/traces` with a key gives `200` over HTTP/2, and HTTP/3 answers). The collectors need no change: they use `https://<CTXFLOW_DOMAIN>/v1/traces` in both modes.
- Keep any "cache everything" rule of Cloudflare away from this host: the API must not be cached.
- The Caddy access log shows the Cloudflare address as `remote_ip` and the real client as `client_ip`.

## Upgrade

For an install without Docker (the release binary), follow "Upgrade" in [binary.md](binary.md#upgrade); the steps below are for the compose kit.

What each `CTXFLOW_UPGRADE_MODE` does, and why a schema older than the build stops the server: [Upgrades](https://github.com/ctxflow-sh/ctxflow-core/blob/main/CONTRIBUTING.md#upgrades). The kit sets `auto`: `ctxflow serve` in `core` applies the pending migrations as the owner role in the same process and then starts the server. In `schema-manual` and `manual` it does not migrate.

1. Read the release notes (`CHANGELOG.md`). **Take a backup**: `docker compose run --rm --no-deps backup now` (on a managed database also note the time, for point-in-time recovery). Migrations do not go backwards: a bad upgrade is undone by restoring (see Roll back). Note the current version.
2. Move the kit to the new release, so the kit and the image are the same version: download `ctxflow-deploy_<new version>.tar.gz` and extract it over the same folder (`tar xzf ctxflow-deploy_<new version>.tar.gz --strip-components=1 -C <your kit folder>`). Your `.env` and `origin/` stay, because the archive does not hold them. Compare `.env.example` with your `.env` for new variables. Extracting over the folder keeps files that a newer kit no longer has: remove by hand the ones the release notes say were dropped, or extract into a new folder and copy `.env` and `origin/` over. (From a git clone: `git fetch --tags && git checkout v<new version>`.)
3. Set the new `CTXFLOW_VERSION` in `.env`, then:

   ```sh
   docker compose pull --ignore-buildable && docker compose build backup && docker compose up -d --wait
   ```

   (`--ignore-buildable` skips the backup image, which is built here, not pulled.)

`up` runs `bootstrap-roles` again and replaces `core`. In `auto` the new `core` applies the pending migrations before the server starts. Then check `/api/v1/health`. What to expect:

- **A failed migration.** `core` exits; the kit's restart policy (`unless-stopped`) starts it again and it retries `migrate`. That is safe: a migration runs in one transaction (the concurrent index builds run outside one and are repeated by the retry), earlier ones stay applied, and a lock timeout can clear on a retry. See it with `docker compose logs core`. If the same migration keeps failing, fix the cause (the log names it) before you go on.
- **Downtime** is the restart of `core` (seconds) plus the migrations. For a big database the healthcheck gives `core` 10 minutes (`start_period`) and it shows `starting` while its log has `migrate: applied ...` lines. After 10 minutes the container turns `unhealthy`, `up --wait` returns an error and the services that wait for `core` (Caddy) do not start, while the migration goes on. Wait until the `migrate: applied` lines stop (`docker compose logs -f core`) and run `docker compose up -d --wait` again. For an upgrade you expect to be slow, apply the schema first, in a window you choose: `docker compose run --rm --no-deps core migrate`, then `up`. Migrations that build indexes on the big tables do it without blocking writes (`CREATE INDEX CONCURRENTLY`); the release notes name any migration that locks tables.
- **Data rebuild.** When a release changes how stored data is read, `core` re-projects it in the background after it starts. An instance admin has the warning "Data rebuild pending" in the notification bell (it blocks nothing) until it ends: views can show incomplete or older-format data meanwhile. By hand: `docker compose run --rm --no-deps core rebuild` (`--dry-run` lists the work; options and exit codes: `core rebuild --help`, and [Evidence ledger](https://github.com/ctxflow-sh/ctxflow-core/blob/main/docs/internals.md#evidence-ledger), Span rebuild).
- **`schema-manual` and `manual`.** `core` does not migrate: run `docker compose run --rm --no-deps core migrate` before `up` (in `manual` also `rebuild` after it). Without it the server refuses to start and names the missing migration.
- **Several instances** (rolling upgrade): supported from the previous release only; the release notes say when a migration does not allow it. What happens in the overlap: [Upgrades](https://github.com/ctxflow-sh/ctxflow-core/blob/main/CONTRIBUTING.md#upgrades).
- **Going back one image version** without a restore: extract the kit of the old release over the folder (as in Roll back), set `CTXFLOW_VERSION=<old version>` and `up`. It is supported one release back: the older server starts on the newer schema because migrations keep the previous release working. A newer schema only logs a warning. Data written meanwhile stays. If it does not start, restore (Roll back).
- **Required variables.** `CTXFLOW_AUTH_SECRET` and `CTXFLOW_BASE_URL` are required. In this kit the base URL is not a variable of `.env`: `docker-compose.yml` builds `CTXFLOW_BASE_URL` as `https://$CTXFLOW_DOMAIN`. If you run the image without this kit, set both variables yourself. Keep the value of `CTXFLOW_AUTH_SECRET` across upgrades: a new value logs every user out and makes the encrypted stored data unreadable: the OAuth signing keys and client secrets and the license renewal token (see Rotate secrets).

## Recover a user who forgot the password

Run the command in the `core` container; it needs only the database, not mail and not a signed-in user:

```sh
docker compose run --rm core reset-password --email user@example.com
```

It prints a single-use link (30 minutes) that opens the reset page of the instance; setting the password there signs the user in and ends their other sessions. A user with no password (email link, Google or GitHub only) is refused. Options and failure codes: [binary.md](binary.md), "Recover a user who forgot the password".

## Undo a deletion without the app

The app restores a deleted environment, project or organization during the 7-day grace period (`POST .../restore`, see `README.md`, "Deletion"). In the web app: an owner finds a deleted organization on the page that lists the organizations to restore (open it from the organization selector or the onboarding page) and uses "Cancel deletion"; an owner or admin finds a deleted project at the end of the Projects page, and a deleted environment at the end of the environments list of its project, with the same button. After the 7 days, or after "Delete now", nothing can be restored. If you cannot use the app, call the same database function with `psql` connected to the `ctxflow` database as the owner role (`ctxflow`) (the migration connection; use `-v ON_ERROR_STOP=1`). The owner may `SET ROLE ctxflow_purger`, which owns the function. Do not clear `deleted_at` by hand: the `UPDATE` matches no row.

```sql
begin;
set local role ctxflow_purger;
-- The tenant is the organization id. Use the same one in the call below.
select set_config('app.tenant_id', '<organization id>', true);
-- environment: select ctxflow_cancel_deletion('environment', '<organization id>', '<project id>', '<environment id>', null);
-- project:     select ctxflow_cancel_deletion('project', '<organization id>', '<project id>', null, null);
-- organization:
select ctxflow_cancel_deletion('organization', '<organization id>', null, null, '<owner user id>');
commit;
```

Use one of the three `select` lines. The function answers `restored`, `not_pending` (nothing is marked deleted there), `parent_deleted` (restore the project or organization first) or `purge_started` (the 7 days are over, the purge deleted rows already, or it was deleted now: it cannot be undone). It gives back only the API keys that the delete revoked, and writes a `cancelled` row to `purge_audit` (the last argument is the id of the user to record; for an organization it must be the id of an owner of it, otherwise the answer is `forbidden`). An organization restore does not bring back its cancelled invitations, and sessions stay on the organization they moved to: the owner picks it again in the selector.

## Backups

The `backup` service (profile `backup`, on by default in `.env.example`) runs `pg_dump` of the one database `CTXFLOW_DB_NAME` once a day at `CTXFLOW_BACKUP_HOUR_UTC` (UTC; the first one at the next such hour after the start, so take one by hand after the first deploy) and uploads it to `s3://<bucket>/<prefix>/ctxflow-<db>-<UTC timestamp>.dump[.age]`. A dump that does not read back (`pg_restore --list`) is not uploaded. Dumps older than `CTXFLOW_BACKUP_RETENTION_DAYS` (default 14) are deleted after each backup; the newest one is never deleted. Only the dumps of the configured database (`CTXFLOW_DB_NAME`) are listed, restored with `latest` or deleted by retention; another database under the same prefix is never touched. A failed upload, listing or deletion counts as a failed backup: the log says `ERROR`, the success ping is not sent, and it retries every hour (a retry after a failed cleanup uploads a new dump again). Set `CTXFLOW_BACKUP_PING_URL` to a dead-man's-switch monitor (it is called after each success) to learn when backups stop.

**Which role dumps.** The tables use `FORCE ROW LEVEL SECURITY` and the owner role is not `BYPASSRLS`. Measured: `pg_dump` as the owner fails (`query would be affected by row-level security policy`), and with `--enable-row-security` it succeeds but writes tables such as `api_key` **empty**, with no error. So the backup connects as the admin (`CTXFLOW_DB_ADMIN_USER`, a superuser or `BYPASSRLS`), which reads every row. The connection is given with the libpq variables (`PGHOST`, `PGUSER`, `PGPASSWORD`, ...), so no password is in a command line (`ps` on the host shows none). The backup service holds only the admin connection, not the owner and app passwords. The script refuses to run with a role that is neither. Format: custom (`-Fc`, compressed), restored with `pg_restore`.

**What is not in a backup.** Only that database. The roles (a restore creates them again from the passwords of `.env`), `.env` itself (keep `CTXFLOW_AUTH_SECRET` and the three passwords in a password manager: a restore needs the same ones), the Caddy volumes (certificates are issued again) and the Docker volume `pgdata` as files.

**Encryption.** If `CTXFLOW_BACKUP_AGE_RECIPIENT` is set the dump is encrypted with [age](https://age-encryption.org) before it leaves the server (a public key: the server cannot decrypt old backups). Without it, the dump is stored unencrypted and the log warns. **Backups may contain text:** by default the SDK sends the text of prompts, answers, chunks, tool results and errors, and the core keeps it in `span_text` while the project's «Store text» is on, for its retention (30 days by default). A dump holds the text that was stored when it ran, and the text stays in the dump after the core's retention deletes it, until the dump itself expires (`CTXFLOW_BACKUP_RETENTION_DAYS`). The database also holds API key hashes, emails and metadata: encrypt.

```sh
docker compose run --rm --no-deps backup list        # backups in the bucket
docker compose run --rm --no-deps backup now         # one backup now
docker compose logs -f backup
```

### Restore

`restore` loads a dump into an **empty** database, then creates the roles, gives the database to the owner role and revokes `TEMPORARY` from `PUBLIC` (it runs the same SQL as `bootstrap-roles`), loads the dump in one transaction (`pg_restore --single-transaction`: it loads everything or nothing) and runs `ANALYZE` (a restored database has no planner statistics until it does). It refuses a database that already has tables. The target is `CTXFLOW_RESTORE_DB` (default: the scratch database `ctxflow_restore`, not production). To restore into production, stop `core` first and set `CTXFLOW_RESTORE_DB=ctxflow` on an empty database (see Roll back). `--no-deps` keeps compose from starting other services; it is a habit here, not a requirement.

The `restore` service (profile `tools`, never started by `up`) holds the role passwords. The age private key goes in on stdin from **your machine**; it is never stored on the server:

```sh
# from your machine, over ssh; this loads into the scratch database ctxflow_restore (CTXFLOW_RESTORE_DB picks another):
ssh server 'cd ctxflow-core/deploy && docker compose run --rm --no-deps -T restore latest' < backup.key
# or an object name from `backup list` instead of `latest`; unencrypted backups need no stdin (omit -T and the redirect)
```

Drill (do it once before you need it, and after each major change). It restores next to production, in the database `ctxflow_restore`. The count queries run through the same container, so they work with an external Postgres and any admin user (run them on the server, in `deploy/`):

```sh
for db in ctxflow ctxflow_restore; do
  docker compose run --rm --no-deps --entrypoint psql restore -d $db -Atc \
    "select 'org',count(*) from organization union all select 'api_key',count(*) from api_key
     union all select 'evidence_event',count(*) from evidence_event union all select 'span',count(*) from span"
done
# the smoke test: the role the server uses (ctxflow_app) must read the restored database
docker compose run --rm --no-deps --entrypoint sh restore -c \
  'PGUSER=ctxflow_app PGPASSWORD="$CTXFLOW_APP_PASSWORD" psql -d ctxflow_restore -Atc "select max(version_id) from goose_db_version" -c "select count(*) from organization"'
docker compose run --rm --no-deps --entrypoint psql restore -d template1 -c 'drop database ctxflow_restore'   # clean up
```

The counts of the two databases must be the same. The smoke test prints the newest migration the dump holds and the number of organizations: it fails when the roles, their grants or the passwords of `.env` do not fit the restored database, which the admin counts do not show.

### Roll back

Use it when an upgrade went wrong and going back one image version is not enough (a migration cannot be undone). You lose the data written since the backup you restore. With a managed database that has point-in-time recovery, restore to a time before the upgrade instead, and start the old version on it.

```sh
cd <your kit folder>
docker compose stop core caddy backup                    # nothing may write
tar xzf ctxflow-deploy_<old version>.tar.gz --strip-components=1   # the kit of the old release over this folder (from a git clone: git checkout v<old version>); set CTXFLOW_VERSION=<old version> in .env
docker compose run --rm --no-deps --entrypoint psql restore -d template1 \
  -c 'drop database ctxflow with (force)' -c 'create database ctxflow'    # an empty database (CTXFLOW_DB_NAME)
docker compose pull --ignore-buildable && docker compose build backup
CTXFLOW_RESTORE_DB=ctxflow docker compose run --rm --no-deps -T restore <backup made before the upgrade> < backup.key   # stdin from your machine, as above
docker compose up -d --wait
```

The backup of Upgrade step 1 is the newest one before the upgrade (`backup list` shows the times).

### Disaster recovery on a new server

Do First deploy up to the `.env` (same passwords and secrets, same kit version as the backup). Start only the database (`docker compose up -d --wait postgres`; for an external Postgres create the empty `ctxflow` database), restore with `CTXFLOW_RESTORE_DB=ctxflow docker compose run --rm --no-deps -T restore latest < backup.key` (stdin from your machine, as above), then run the smoke test of the drill above against `ctxflow` (`-d ctxflow`) and `docker compose up -d --wait`. The empty `ctxflow` database that the Postgres container creates is accepted. Restored data keeps working only with the same `CTXFLOW_AUTH_SECRET` (else users sign in again).

## Rotate secrets

| Secret                                           | Effect of changing it                                                                                                                                                                                                                                        | How                                                                                             |
| ------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------- |
| `CTXFLOW_AUTH_SECRET`                            | Every session and pending magic link is invalid: all users sign in again. The stored license renewal token is encrypted with this secret and can no longer be read: see the note below the table.                                                            | Edit `.env`, `docker compose up -d core`.                                                       |
| `CTXFLOW_APP_PASSWORD`, `CTXFLOW_OWNER_PASSWORD` | `bootstrap-roles` sets the new passwords in the database; `core` restarts with the new URL. Short outage.                                                                                                                                                    | Edit `.env`, `docker compose up -d --wait` (it runs `bootstrap-roles`, then restarts `core`).   |
| `CTXFLOW_DB_ADMIN_PASSWORD`                      | Internal Postgres: the container only reads it on the first start, so change it in the database first (`ALTER ROLE postgres PASSWORD '...'`), then in `.env`. External: change it at the provider, then in `.env`. Used by `bootstrap-roles` and the backup. | `docker compose up -d --wait`.                                                                  |
| S3 keys                                          | Backups fail until `.env` has the new key.                                                                                                                                                                                                                   | Edit `.env`, `docker compose up -d backup`, run `docker compose run --rm --no-deps backup now`. |
| API keys (ingestion)                             | Revoke in the UI (project page) and create a new one; the collectors need the new key.                                                                                                                                                                       | UI.                                                                                             |
| `age` key pair                                   | Old backups need the old private key. Keep it until they expire.                                                                                                                                                                                             | New recipient in `.env`, `docker compose up -d backup`.                                         |

**License after changing `CTXFLOW_AUTH_SECRET`.** The renewal token that the ctxflow hub gave the instance is stored encrypted with this secret. With another secret the core cannot decrypt it and treats the instance as not activated: "Renew now" fails with `not_activated`, and the cert that is stored keeps working until it expires (then grace, then expired). What to do:

- With `CTXFLOW_LICENSE_KEY` in `.env`: nothing to do. Changing `.env` restarts `core`, and at its start `core` activates again with the key (`StartEnvActivation`: it runs when the stored license has no readable renewal token) and stores a new token under the new secret. If the ctxflow hub cannot be reached then, the background sync that requests start tries again later.
- Without the key (an activation token from the UI): activate again on the license page of the instance admin, and confirm the replace.
- With `CTXFLOW_LICENSE_CERT` (offline): nothing, the cert does not use a renewal token.

## Logs and monitoring

- Logs: `docker compose logs -f core` (the app; magic links appear here only with `CTXFLOW_MAIL_TRANSPORT=log`), `caddy` (JSON access log and certificate events), `backup`, `postgres`. Docker keeps 5 files of 10 MB per service (`json-file` driver); ship them to a log service if you need more history.
- Uptime monitor, two probes: `https://<domain>/api/v1/health` (liveness: 200 while the process and the database answer, else 503) and `https://<domain>/api/v1/health/ingest` (**503 means ingest stopped**: no trace for `CTXFLOW_INGEST_STALE_HOURS` hours; 200 `fresh`, or `empty` when no trace arrived yet). Alert on any non-200. Without `CTXFLOW_INGEST_STALE_HOURS` the ingest probe always answers 200 `off`.
- Client IP and IPv6: Caddy gives the core the client address for rate limits. Docker publishes IPv4 only by default; an IPv6 client then reaches Caddy through the Docker proxy and all IPv6 clients share one rate-limit bucket. Enable Docker IPv6 (`ipv6` and `ip6tables` in `/etc/docker/daemon.json`) or accept it.
- Magic-link tokens are removed from the Caddy access log (the `token` query parameter).
- Disk: watch the free space of the Docker volume (`pgdata`), and the backup bucket size.
- Containers: `docker compose ps` shows the health of `core` and `postgres`; `restart: unless-stopped` brings them back after a reboot (Docker must start at boot: `systemctl enable docker`).

## Files

| File                                        | Purpose                                                                                                                                                |
| ------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `docker-compose.yml`                        | The stack (profiles `internal-db` and `backup`)                                                                                                        |
| `Caddyfile.direct`, `Caddyfile.cloudflare`  | The two edge modes: TLS, HTTP to HTTPS, headers, 8 MB body limit (OTLP is capped at 5 MB by the core), client IP header. Chosen by `CTXFLOW_EDGE_MODE` |
| `cloudflare-ips.caddy`, `cloudflare-ips.sh` | Cloudflare ranges trusted in `cloudflare` mode, and the script that refreshes them                                                                     |
| `origin/`                                   | Cloudflare Origin Certificate (`origin.pem`, `origin.key`), git-ignored                                                                                |
| `.env.example`                              | Every variable, with comments                                                                                                                          |
| `backup/`                                   | Image (`postgres:17-alpine` + aws-cli + age) and `backup.sh` (`daemon`, `now`, `list`, `restore`)                                                      |

Another Postgres major than 17 in an external server: build the backup image with the same or a newer version (`PG_VERSION` build argument in `backup/Dockerfile`). Third-party images are pinned by tag and digest (`postgres:17.11@sha256:...`, `caddy:2.11@sha256:...`); update both together, on purpose, with a backup first (`docker buildx imagetools inspect <tag>` prints the digest). The backup image is built on the `postgres` alpine image of the same version and is not pinned by digest.
