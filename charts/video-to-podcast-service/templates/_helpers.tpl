{{/*
Expand the name of the chart.
*/}}
{{- define "video-to-podcast-service.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "video-to-podcast-service.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "video-to-podcast-service.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "video-to-podcast-service.labels" -}}
helm.sh/chart: {{ include "video-to-podcast-service.chart" . }}
{{ include "video-to-podcast-service.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "video-to-podcast-service.selectorLabels" -}}
app.kubernetes.io/name: {{ include "video-to-podcast-service.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Component names. The chart ships two independently-deployable components (api, ui)
served under a single ingress. Each gets a distinct resource name suffix.
*/}}
{{- define "video-to-podcast-service.api.name" -}}
{{- printf "%s-api" (include "video-to-podcast-service.fullname" .) -}}
{{- end }}

{{- define "video-to-podcast-service.ui.name" -}}
{{- printf "%s-ui" (include "video-to-podcast-service.fullname" .) -}}
{{- end }}

{{/*
API selector labels — include a component label so the api and ui deployments
never cross-select each other's pods.
*/}}
{{- define "video-to-podcast-service.api.selectorLabels" -}}
{{ include "video-to-podcast-service.selectorLabels" . }}
app.kubernetes.io/component: api
{{- end }}

{{/*
UI selector labels.
*/}}
{{- define "video-to-podcast-service.ui.selectorLabels" -}}
{{ include "video-to-podcast-service.selectorLabels" . }}
app.kubernetes.io/component: ui
{{- end }}

{{/*
API labels (common labels + api component).
*/}}
{{- define "video-to-podcast-service.api.labels" -}}
{{ include "video-to-podcast-service.labels" . }}
app.kubernetes.io/component: api
{{- end }}

{{/*
UI labels (common labels + ui component).
*/}}
{{- define "video-to-podcast-service.ui.labels" -}}
{{ include "video-to-podcast-service.labels" . }}
app.kubernetes.io/component: ui
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "video-to-podcast-service.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "video-to-podcast-service.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Resolve the public base URL the API uses to build absolute RSS/audio links.
Precedence: explicit .Values.publicBaseURL, else derive https://<first ingress
host> when ingress is enabled with a host, else empty (API falls back to request
headers — only correct for direct, non-proxied access).
*/}}
{{- define "video-to-podcast-service.publicBaseURL" -}}
{{- if .Values.publicBaseURL -}}
{{- .Values.publicBaseURL -}}
{{- else if and .Values.ingress.enabled .Values.ingress.hosts -}}
{{- $host := (first .Values.ingress.hosts).host -}}
{{- $scheme := ternary "https" "http" (not (empty .Values.ingress.tls)) -}}
{{- printf "%s://%s" $scheme $host -}}
{{- end -}}
{{- end }}
