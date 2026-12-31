{{/* Env of the server, as the `core` service of deploy/docker-compose.yml. */}}
{{- define "ctxflow.coreEnv" -}}
{{- $baseUrl := required "baseUrl is required, for example https://ctxflow.example.com" .Values.baseUrl -}}
{{- $db := .Values.database -}}
{{- $host := required "database.host is required" $db.host -}}
{{- $secret := include "ctxflow.secretName" . -}}
{{ include "ctxflow.secretEnv" (list "CTXFLOW_OWNER_PASSWORD" $secret "db-owner-password" false) }}
{{ include "ctxflow.secretEnv" (list "CTXFLOW_APP_PASSWORD" $secret "db-app-password" false) }}
- name: CTXFLOW_DATABASE_MIGRATION_URL
  value: {{ include "ctxflow.databaseUrl" (list . "ctxflow" "CTXFLOW_OWNER_PASSWORD" $host) | quote }}
- name: CTXFLOW_DATABASE_URL
  value: {{ include "ctxflow.databaseUrl" (list . "ctxflow_app" "CTXFLOW_APP_PASSWORD" (default $host $db.appHost)) | quote }}
{{ include "ctxflow.secretEnv" (list "CTXFLOW_AUTH_SECRET" $secret "auth-secret" false) }}
- name: CTXFLOW_BASE_URL
  value: {{ $baseUrl | quote }}
{{- $names := dict "upgradeMode" "CTXFLOW_UPGRADE_MODE" "signup" "CTXFLOW_SIGNUP" "instanceAdmins" "CTXFLOW_INSTANCE_ADMINS" "authMethods" "CTXFLOW_AUTH_METHODS" "mailFrom" "CTXFLOW_MAIL_FROM" "mailTransport" "CTXFLOW_MAIL_TRANSPORT" "googleClientId" "CTXFLOW_GOOGLE_CLIENT_ID" "githubClientId" "CTXFLOW_GITHUB_CLIENT_ID" "trustedIpHeader" "CTXFLOW_TRUSTED_IP_HEADER" "versionCheck" "CTXFLOW_VERSION_CHECK" }}
{{- range $key, $value := .Values.config }}
{{- if not (hasKey $names $key) }}
{{- fail (printf "config.%s is not a known setting; use extraEnv for other variables" $key) }}
{{- end }}
{{- /* An unquoted on/off in a values file is a boolean. */}}
{{- if and (eq $key "versionCheck") (kindIs "bool" $value) }}
{{- $value = ternary "on" "off" $value }}
{{- end }}
{{- $text := include "ctxflow.string" (default "" $value) }}
{{- if $text }}
- name: {{ get $names $key }}
  value: {{ $text | quote }}
{{- end }}
{{- end }}
{{- range $env, $key := dict "CTXFLOW_SMTP_URL" "smtp-url" "CTXFLOW_GOOGLE_CLIENT_SECRET" "google-client-secret" "CTXFLOW_GITHUB_CLIENT_SECRET" "github-client-secret" "CTXFLOW_LICENSE_KEY" "license-key" "CTXFLOW_LICENSE_CERT" "license-cert" }}
{{ include "ctxflow.secretEnv" (list $env $secret $key true) }}
{{- end }}
{{- end -}}

{{/* Env of bootstrap-roles: the admin connection as libpq variables. Argument: (list $ secretName). */}}
{{- define "ctxflow.bootstrapEnv" -}}
{{- $root := index . 0 -}}
{{- $secret := index . 1 -}}
{{- $db := $root.Values.database -}}
- name: PGHOST
  value: {{ required "database.host is required" $db.host | quote }}
- name: PGPORT
  value: {{ int $db.port | toString | quote }}
- name: PGUSER
  value: {{ $db.adminUser | quote }}
{{ include "ctxflow.secretEnv" (list "PGPASSWORD" $secret "db-admin-password" false) }}
- name: PGDATABASE
  value: {{ $db.name | quote }}
- name: PGSSLMODE
  value: {{ $db.sslMode | quote }}
- name: CTXFLOW_DB
  value: {{ $db.name | quote }}
{{ include "ctxflow.secretEnv" (list "CTXFLOW_OWNER_PASSWORD" $secret "db-owner-password" false) }}
{{ include "ctxflow.secretEnv" (list "CTXFLOW_APP_PASSWORD" $secret "db-app-password" false) }}
{{- end -}}
