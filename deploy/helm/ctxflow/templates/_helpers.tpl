{{- define "ctxflow.name" -}}
{{- .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* At most 47 characters, so that the suffixes of the resources stay within 63. */}}
{{- define "ctxflow.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 47 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 47 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "ctxflow.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
app.kubernetes.io/name: {{ include "ctxflow.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | replace "+" "_" | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/* The component keeps the pods of the bootstrap-roles Job out of the Service. */}}
{{- define "ctxflow.selectorLabels" -}}
app.kubernetes.io/name: {{ include "ctxflow.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: core
{{- end -}}

{{- define "ctxflow.image" -}}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) -}}
{{- end -}}

{{- define "ctxflow.secretName" -}}
{{- default (include "ctxflow.fullname" .) .Values.secrets.existingSecret -}}
{{- end -}}

{{- define "ctxflow.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "ctxflow.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/* securityContext and resources of a container, the same for the server and the Job. */}}
{{- define "ctxflow.containerSettings" -}}
{{- with .Values.securityContext -}}
securityContext:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.resources }}
resources:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{/* Where the pods run, the same for the server and the Job. */}}
{{- define "ctxflow.scheduling" -}}
{{- with .Values.nodeSelector -}}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{/* A value as an environment string. YAML numbers arrive as floats (5242880 would print as 5.24288e+06). */}}
{{- define "ctxflow.string" -}}
{{- if and (kindIs "float64" .) (eq (float64 (int64 .)) .) -}}
{{- int64 . -}}
{{- else -}}
{{- toString . -}}
{{- end -}}
{{- end -}}

{{/* A required value of secrets.*, used when the chart creates the Secret. Argument: (list $ "key"). */}}
{{- define "ctxflow.requiredSecret" -}}
{{- $root := index . 0 -}}
{{- $key := index . 1 -}}
{{- required (printf "secrets.%s is required (or set secrets.existingSecret)" $key) (index $root.Values.secrets $key) -}}
{{- end -}}

{{/* An env entry read from a Secret. Argument: (list "ENV_NAME" "secret-name" "key" optional). */}}
{{- define "ctxflow.secretEnv" -}}
- name: {{ index . 0 }}
  valueFrom:
    secretKeyRef:
      name: {{ index . 1 }}
      key: {{ index . 2 }}
      {{- if index . 3 }}
      optional: true
      {{- end }}
{{- end -}}

{{/* A postgres URL. Kubernetes expands the password from a variable defined before. Argument: (list $ role passwordVar host). */}}
{{- define "ctxflow.databaseUrl" -}}
{{- $db := (index . 0).Values.database -}}
{{- printf "postgres://%s:$(%s)@%s:%d/%s?sslmode=%s" (index . 1) (index . 2) (index . 3) (int $db.port) $db.name $db.sslMode -}}
{{- end -}}

{{/* The env list with extraEnv added. A name that the chart sets already is an error. Argument: (list $ envYaml). */}}
{{- define "ctxflow.env" -}}
{{- $root := index . 0 -}}
{{- $env := fromYamlArray (index . 1) -}}
{{- $names := dict -}}
{{- range $env -}}
{{- $_ := set $names .name true -}}
{{- end -}}
{{- range $name, $value := $root.Values.extraEnv -}}
{{- if hasKey $names $name -}}
{{- fail (printf "extraEnv.%s: the chart sets this variable already; use the value of the chart" $name) -}}
{{- end -}}
{{- $env = append $env (dict "name" $name "value" (include "ctxflow.string" $value)) -}}
{{- end -}}
{{- toYaml $env -}}
{{- end -}}
