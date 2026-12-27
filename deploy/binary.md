# Install without Docker

One binary and a PostgreSQL are a complete install: the binary holds the server, the web app, the migrations and the command that creates the database roles. This guide installs a release binary on a Linux server. The binaries for macOS and Windows (amd64 and arm64) run the same commands, but the service example below is for Linux (systemd); use `launchd` or a Windows service manager there. For the compose stack with Postgres, TLS and backups included, see [README.md](https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/README.md).

## Requirements

- **PostgreSQL 16+** (17 recommended), reachable from the server, on a direct connection (not a transaction-mode pooler). An admin user that is a superuser, or (non-superuser, as on many managed providers) has `CREATEROLE`, `CREATEDB` and `BYPASSRLS`: see [README.md](https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/README.md), "External (managed) Postgres". The admin is needed once, for `bootstrap-roles`. The migrations create the `btree_gin` extension, so the server must offer it: it is part of the PostgreSQL contrib package (a separate package on some distributions), and some managed services need it allow-listed first (for example `azure.extensions` on Azure).
- **SMTP** for sign-in links and invitations, or password sign-in only: [README.md](https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/README.md), "Requirements".
- A reverse proxy with TLS in front of the server (below).
- Outbound HTTPS to `hub.ctxflow.sh`: once a day the server checks whether its version is outdated or has a security advisory. You can turn it off with `CTXFLOW_VERSION_CHECK=off`: see [Version check](https://github.com/ctxflow-sh/ctxflow-core/blob/main/docs/configuration.md#version-check).

## Install

Download the archive of your platform from the [release](https://github.com/ctxflow-sh/ctxflow-core/releases) (`ctxflow_<version>_linux_amd64.tar.gz`, or `arm64`), check it against `SHA256SUMS`, and put the binary on the server:

```sh
sha256sum --check --ignore-missing SHA256SUMS
tar xzf ctxflow_<version>_linux_amd64.tar.gz
sudo install -m 755 ctxflow_<version>_linux_amd64/ctxflow /usr/local/bin/ctxflow
sudo install -D -m 644 ctxflow_<version>_linux_amd64/model-prices.json /usr/local/share/ctxflow/model-prices.json
ctxflow help
```

## Create the database and the roles

Create the database (with `psql` as the admin, as below, or in the console of your provider), then run `bootstrap-roles` with the admin connection. It creates the five roles, gives the passwords, hands the database to the owner role `ctxflow`, and checks the end state, all in one transaction. It is safe to run again.

```sh
openssl rand -hex 24   # once for CTXFLOW_OWNER_PASSWORD, once for CTXFLOW_APP_PASSWORD (URL-safe)
psql -h <host> -U <admin> -d postgres -c 'CREATE DATABASE ctxflow'
CTXFLOW_ADMIN_URL=postgres://<admin>:<admin password>@<host>:5432/ctxflow \
CTXFLOW_OWNER_PASSWORD=<owner password> CTXFLOW_APP_PASSWORD=<app password> \
  ctxflow bootstrap-roles
```

**Do not run it with `log_statement = all` on the server:** Postgres then logs the bound values, passwords included. Use the default (`none`, or `ddl`) for this step.

(Another way to give the admin connection, which keeps its password out of the command line: the libpq variables `PGHOST`, `PGUSER`, `PGPASSWORD`, `PGDATABASE`. A database with another name: also set `CTXFLOW_DB`. `ctxflow bootstrap-roles --help` lists the variables.) What the command does and requires: [https://github.com/ctxflow-sh/ctxflow-core/blob/main/README.md](https://github.com/ctxflow-sh/ctxflow-core/blob/main/README.md), "Run in production" and "Database roles".

## Configure

Put the settings in `/etc/ctxflow/ctxflow.env`, readable only by its owner (mode 600). systemd reads the file as root before it starts the service as `ctxflow`, so `root:root` is enough (and the service user cannot read it). The file is `KEY=value`, one per line, with no quotes and no `export`; percent-encode special characters in URLs. [`.env.example`](https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/.env.example) lists every variable with its meaning (the `CTXFLOW_DB_*`, `CTXFLOW_DOMAIN` and backup settings are only for the compose stack); the full reference is [https://github.com/ctxflow-sh/ctxflow-core/blob/main/README.md](https://github.com/ctxflow-sh/ctxflow-core/blob/main/README.md), "Configuration". The minimum:

```sh
HOST=127.0.0.1
PORT=3000
CTXFLOW_BASE_URL=https://ctxflow.example.com
CTXFLOW_AUTH_SECRET=<openssl rand -base64 32>
CTXFLOW_DATABASE_URL=postgres://ctxflow_app:<app password>@<host>:5432/ctxflow?sslmode=require
# The owner role, used only by the migration at start (the default CTXFLOW_UPGRADE_MODE=auto).
CTXFLOW_DATABASE_MIGRATION_URL=postgres://ctxflow:<owner password>@<host>:5432/ctxflow?sslmode=require
CTXFLOW_SMTP_URL=smtps://user:pass@smtp.example.com:465
CTXFLOW_MAIL_FROM=ctxflow@example.com
# The list prices of the models that came in the archive (below).
CTXFLOW_PRICE_LIST_FILE=/usr/local/share/ctxflow/model-prices.json
# The administrators of the instance, comma-separated. The first account must use an email from this list.
CTXFLOW_INSTANCE_ADMINS=admin@example.com
# Behind the proxy below: the header it sets with the client address.
CTXFLOW_TRUSTED_IP_HEADER=x-real-ip
```

`model-prices.json` holds the list prices of the models, used for the cost of a turn when the project has no price of its own. `CTXFLOW_PRICE_LIST_FILE` is its path; unset, the server looks for it next to the executable, so a run from the extracted folder needs no setting. The server also asks for a newer list from time to time: [what it sends, how often and how to turn it off](https://github.com/ctxflow-sh/ctxflow-core/blob/main/docs/configuration.md#list-prices). It keeps that copy in its temporary directory, which `PrivateTmp=true` below empties on each restart; the server then downloads it again.

## Run the migrations

In the default `auto` mode `ctxflow serve` applies the pending migrations before it starts, so there is nothing else to run. To migrate by hand (`CTXFLOW_UPGRADE_MODE=schema-manual`), run `ctxflow migrate` with `CTXFLOW_DATABASE_MIGRATION_URL` set (`ctxflow migrate status` shows where the database is). The modes: [https://github.com/ctxflow-sh/ctxflow-core/blob/main/README.md](https://github.com/ctxflow-sh/ctxflow-core/blob/main/README.md), "Upgrades".

## Run as a service (Linux, systemd)

```sh
sudo useradd --system --no-create-home --shell /usr/sbin/nologin ctxflow
sudo install -d -m 755 -o root -g root /etc/ctxflow
sudo install -m 600 -o root -g root ctxflow.env /etc/ctxflow/ctxflow.env
```

`/etc/systemd/system/ctxflow.service`:

```ini
[Unit]
Description=ctxflow
After=network-online.target postgresql.service
Wants=network-online.target

[Service]
User=ctxflow
Group=ctxflow
EnvironmentFile=/etc/ctxflow/ctxflow.env
ExecStart=/usr/local/bin/ctxflow serve
Restart=on-failure
RestartSec=5
# Time for the server to finish the requests in flight (it waits up to 25 s) before systemd kills it.
TimeoutStopSec=40
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload && sudo systemctl enable --now ctxflow
journalctl -u ctxflow -f                 # one JSON object per line
curl -s http://127.0.0.1:3000/api/v1/health
```

A failed migration makes the service exit; systemd starts it again and it retries (a migration runs in one transaction and is rolled back when it fails; the index builds that run outside one are repeated by the retry, so that is safe). Without a first user, `ctxflow setup` prepares an instance with no browser: [https://github.com/ctxflow-sh/ctxflow-core/blob/main/README.md](https://github.com/ctxflow-sh/ctxflow-core/blob/main/README.md), "Run in production".

## TLS with a reverse proxy

The server speaks plain HTTP. Put a proxy in front and publish only its ports. With Caddy (automatic certificates), `/etc/caddy/Caddyfile`, taken from [`Caddyfile.direct`](https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/Caddyfile.direct) of this kit:

```caddy
ctxflow.example.com {
	encode zstd gzip
	request_body {
		max_size 8MB
	}
	reverse_proxy 127.0.0.1:3000 {
		# Replaces any client-sent value; the server reads it through CTXFLOW_TRUSTED_IP_HEADER=x-real-ip.
		header_up X-Real-IP {remote_host}
	}
}
```

DNS must point to the server and ports 80 and 443 must be open. Behind Cloudflare: [README.md](https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/README.md), "DNS and TLS on Cloudflare".

## Recover a user who forgot the password

With no mail transport and nobody signed in, an operator who can reach the database prints a reset link for the user:

```sh
set -a; . /etc/ctxflow/ctxflow.env; set +a
ctxflow reset-password --email user@example.com
```

The command needs `CTXFLOW_DATABASE_URL`, `CTXFLOW_BASE_URL` and password sign-in in `CTXFLOW_AUTH_METHODS`. It prints a link to `<CTXFLOW_BASE_URL>/reset-password?token=...` that expires in 30 minutes and works once. Setting the password there signs the user in and ends their other sessions. It does not mark the email as verified. It refuses a user with no password (one who signs in with an email link, Google or GitHub). `--json` prints one object (`email`, `link`, `expiresAt`) or, on failure, `error` and `code`.

## Backups

Back up the database with `pg_dump`; which role must dump and why, what a backup does not hold (the roles, the env file, `CTXFLOW_AUTH_SECRET`) and how to restore: [README.md](https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/README.md), "Backups" and "Restore". Keep `/etc/ctxflow/ctxflow.env` in a password manager: a restore needs the same secrets. The scheduled upload to S3 is part of the compose stack only; on a binary install run `pg_dump` from cron or your provider's backups.

## Upgrade

Read the release notes (`CHANGELOG.md`) and take a backup first: migrations do not go backwards. Then replace the binary and restart (the archive holds one folder, `ctxflow_<new version>_linux_amd64/`); in `auto` mode the new version migrates the database before it starts.

```sh
tar xzf ctxflow_<new version>_linux_amd64.tar.gz
sudo install -m 755 ctxflow_<new version>_linux_amd64/ctxflow /usr/local/bin/ctxflow
sudo install -D -m 644 ctxflow_<new version>_linux_amd64/model-prices.json /usr/local/share/ctxflow/model-prices.json
sudo systemctl restart ctxflow
```

When a release adds a role, its notes say so: run `ctxflow bootstrap-roles` again before the restart (it is safe to repeat). More on what to expect, and on rolling back: [README.md](https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/README.md), "Upgrade" and "Roll back".
