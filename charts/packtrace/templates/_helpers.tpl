{{- define "packtrace.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "packtrace.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else if contains (include "packtrace.name" .) .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name (include "packtrace.name" .) | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}

{{- define "packtrace.selectorLabels" -}}
app.kubernetes.io/name: {{ include "packtrace.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "packtrace.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "packtrace.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- define "packtrace.image" -}}
{{- if .Values.image.digest }}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest }}
{{- else }}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) }}
{{- end }}
{{- end }}

{{/* helm upgrade --reuse-values keeps the defaults of the old chart, which can lack the map or its key. */}}
{{- define "packtrace.postgresqlSecret" -}}
{{- default "" (default dict .Values.postgresql).existingSecret }}
{{- end }}

{{- define "packtrace.postgresqlKey" -}}
{{- default "url" (default dict .Values.postgresql).key }}
{{- end }}

{{/* The Secret with the password of the first admin, or empty. */}}
{{- define "packtrace.adminSecret" -}}
{{- $admin := default dict .Values.admin }}
{{- if $admin.generateSecret }}
{{- include "packtrace.fullname" . }}-admin
{{- else }}
{{- default "" $admin.existingSecret }}
{{- end }}
{{- end }}

{{/* A generated Secret has one fixed key. */}}
{{- define "packtrace.adminKey" -}}
{{- $admin := default dict .Values.admin }}
{{- if $admin.generateSecret }}password{{ else }}{{ default "password" $admin.key }}{{ end }}
{{- end }}

{{- define "packtrace.claimName" -}}
{{- default (include "packtrace.fullname" .) .Values.persistence.existingClaim }}
{{- end }}
