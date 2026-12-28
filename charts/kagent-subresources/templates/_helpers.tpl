{{- define "kagent-subresources.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "kagent-subresources.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name (include "kagent-subresources.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "kagent-subresources.labels" -}}
app.kubernetes.io/name: {{ include "kagent-subresources.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{- define "kagent-subresources.selectorLabels" -}}
app.kubernetes.io/name: {{ include "kagent-subresources.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "kagent-subresources.image" -}}
{{- $tag := .Values.image.tag | default .Chart.Version -}}
{{- printf "%s:%s" .Values.image.repository $tag -}}
{{- end -}}
