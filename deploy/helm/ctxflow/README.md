# ctxflow Helm chart

[ctxflow](https://ctxflow.sh) is observability for LLM applications and AI agents, built on OpenTelemetry. Documentation: [docs.ctxflow.sh](https://docs.ctxflow.sh).

Runs the self-hosted ctxflow core on Kubernetes, against an **external** PostgreSQL: the chart installs no database, no TLS proxy and no backups. The core is source-available under [ELv2](https://github.com/ctxflow-sh/ctxflow-core/blob/main/LICENSE). For a single server without Kubernetes, use the [Compose kit](https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/README.md).

## Requirements

- **Kubernetes 1.31+**.
- **PostgreSQL 16+** (17 recommended) with the `btree_gin` extension available, and an empty database (`ctxflow`) that you create.
- **An admin user** that is a superuser, or has `CREATEROLE` and `BYPASSRLS`, plus `CREATEDB` to hand the database over to the owner role. [Why, and how this works on managed services](https://github.com/ctxflow-sh/ctxflow-core/blob/main/deploy/README.md#external-managed-postgres).
- `database.host` is the **direct** endpoint. A transaction pooler is only for the app (`database.appHost`), not for the migrations.
- **HTTPS** in front of the server, on the host name of `baseUrl`: an Ingress (`ingress.*`) or your own proxy.

## Install

Generate the secrets. The database passwords are put into connection URLs, so they must be URL-safe:

```sh
kubectl create namespace ctxflow
kubectl -n ctxflow create secret generic ctxflow-secrets \
  --from-literal=auth-secret="$(openssl rand -base64 32)" \
  --from-literal=db-admin-password='<password of the admin user>' \
  --from-literal=db-owner-password="$(openssl rand -hex 24)" \
  --from-literal=db-app-password="$(openssl rand -hex 24)"
```

`values.yaml`:

```yaml
baseUrl: https://ctxflow.example.com
database:
  host: db.example.com
  adminUser: postgres
secrets:
  existingSecret: ctxflow-secrets
config:
  instanceAdmins: you@example.com
ingress:
  enabled: true
  className: nginx
  annotations:
    nginx.ingress.kubernetes.io/proxy-body-size: 8m
  hosts:
    - host: ctxflow.example.com
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: ctxflow-tls
      hosts:
        - ctxflow.example.com
```

```sh
helm install ctxflow oci://ghcr.io/ctxflow-sh/charts/ctxflow --version <X.Y.Z> -n ctxflow -f values.yaml
```

`<X.Y.Z>` is a ctxflow release: the chart has the version of the release and brings its image. From a clone of the repository, use `deploy/helm/ctxflow` as the chart and set `image.tag` to a release.

Keep a copy of the Secret: a restore of the database needs the same passwords, and another `auth-secret` signs every user out and makes the encrypted stored data unreadable.

The chart can make the Secret itself (`secrets.authSecret` and the other values). Then the secrets are also in the Helm release.

The first start creates the database roles (a Job, before the other resources) and applies the migrations (the server, at start). The startup probe allows 10 minutes: raise `startupProbe.failureThreshold` for long migrations, since a killed start runs the migration again.

## Values

| Value                                                  | Default                                   | Meaning                                                                                                               |
| ------------------------------------------------------ | ----------------------------------------- | --------------------------------------------------------------------------------------------------------------------- |
| `baseUrl`                                              | required                                  | Public URL of the app (`CTXFLOW_BASE_URL`)                                                                            |
| `image.repository`, `image.tag`, `image.pullPolicy`    | GHCR image, `appVersion`, `IfNotPresent`  | Image of the core                                                                                                     |
| `imagePullSecrets`                                     | `[]`                                      | Pull secrets                                                                                                          |
| `database.host`                                        | required                                  | Direct endpoint of PostgreSQL                                                                                         |
| `database.port`, `database.name`                       | `5432`, `ctxflow`                         |                                                                                                                       |
| `database.sslMode`                                     | `require`                                 | `disable`, `require` or `verify-full`                                                                                 |
| `database.appHost`                                     | `database.host`                           | Pooled endpoint, for the app only                                                                                     |
| `database.adminUser`                                   | `postgres`                                | Admin user of the `bootstrap-roles` Job                                                                               |
| `secrets.existingSecret`                               | `""`                                      | Your Secret. Keys below                                                                                               |
| `secrets.authSecret`                                   | required without `existingSecret`         | Key `auth-secret`: signs sessions, 32+ characters                                                                     |
| `secrets.dbAdminPassword`                              | required without `existingSecret`         | Key `db-admin-password`. Not needed with `bootstrapRoles.enabled: false`                                              |
| `secrets.dbOwnerPassword`, `secrets.dbAppPassword`     | required without `existingSecret`         | Keys `db-owner-password`, `db-app-password` (URL-safe)                                                                |
| `secrets.smtpUrl`                                      | `""`                                      | Key `smtp-url`                                                                                                        |
| `secrets.googleClientSecret`, `.githubClientSecret`    | `""`                                      | Keys `google-client-secret`, `github-client-secret`                                                                   |
| `secrets.licenseKey`, `secrets.licenseCert`            | `""`                                      | Keys `license-key`, `license-cert`                                                                                    |
| `config.upgradeMode`                                   | `auto`                                    | `auto`, `schema-manual` or `manual` (see Upgrade)                                                                     |
| `config.signup`, `.instanceAdmins`, `.authMethods`     | server default                            | Who can sign up, instance administrators, sign-in methods                                                             |
| `config.mailFrom`, `.mailTransport`                    | server default                            | Mail sender and transport                                                                                             |
| `config.googleClientId`, `.githubClientId`             | server default                            | OAuth sign-in                                                                                                         |
| `config.trustedIpHeader`                               | `""`                                      | Header with the client address that your proxy sets and replaces (`x-real-ip`). Without it, rate limits are per proxy |
| `config.versionCheck`                                  | on                                        | See Version check below                                                                                               |
| `extraEnv`                                             | `{}`                                      | Any other variable, as `NAME: value`, for the app and the Job                                                         |
| `bootstrapRoles.enabled`                               | `true`                                    | Job that creates the roles. With `false`, create them yourself                                                        |
| `replicaCount`                                         | `1`                                       | With more than one, the sign-in rate limits are multiplied                                                            |
| `startupProbe.failureThreshold`                        | `60`                                      | Start-up time allowed, in steps of 10 seconds                                                                         |
| `resources`, `nodeSelector`, `tolerations`, `affinity` | empty                                     | Scheduling                                                                                                            |
| `podAnnotations`                                       | `{}`                                      | Annotations of the pods                                                                                               |
| `podSecurityContext`, `securityContext`                | non-root, read-only root, no capabilities |                                                                                                                       |
| `serviceAccount.create`, `serviceAccount.name`         | `true`, release name                      |                                                                                                                       |
| `service.type`, `service.port`                         | `ClusterIP`, `3000`                       |                                                                                                                       |
| `ingress.enabled`, `.className`, `.annotations`        | `false`                                   |                                                                                                                       |
| `ingress.hosts`, `ingress.tls`                         | `[]`                                      | As in the example above                                                                                               |

All variables: [configuration reference](https://github.com/ctxflow-sh/ctxflow-core/blob/main/docs/configuration.md).

**`verify-full`.** With a public CA, add `extraEnv: {PGSSLROOTCERT: system}`. The chart does not mount a private CA file.

**Version check.** Once a day the server asks `hub.ctxflow.sh` if its version is outdated or has a security advisory. `config.versionCheck: "off"` (`CTXFLOW_VERSION_CHECK=off`) stops it. [Details](https://github.com/ctxflow-sh/ctxflow-core/blob/main/docs/configuration.md#version-check).

## Upgrade

Read the release notes and take a backup of the database first (the chart makes none). Then install the new chart version:

```sh
helm upgrade ctxflow oci://ghcr.io/ctxflow-sh/charts/ctxflow --version <new X.Y.Z> -n ctxflow -f values.yaml
```

The Job runs again, and in `auto` mode the new pod applies the migrations before it serves. The old pod serves meanwhile: this is supported from the previous release only. If you skip releases, scale the Deployment to 0 first. With `schema-manual` or `manual`, run the `migrate` command of the new image yourself before the upgrade ([Upgrades](https://github.com/ctxflow-sh/ctxflow-core/blob/main/CONTRIBUTING.md#upgrades)). Migrations do not go backwards.

With `existingSecret`, a changed Secret does not restart the pods: run `helm upgrade` (it sets new database passwords), then `kubectl rollout restart`.
