{{/*
Expand the name of the chart.
*/}}
{{- define "mongo-provisioning-operator.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "mongo-provisioning-operator.fullname" -}}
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

{{- define "mongo-provisioning-operator.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "mongo-provisioning-operator.labels" -}}
helm.sh/chart: {{ include "mongo-provisioning-operator.chart" . }}
{{ include "mongo-provisioning-operator.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: mongo-provisioning-operator
{{- end }}

{{- define "mongo-provisioning-operator.selectorLabels" -}}
app.kubernetes.io/name: {{ include "mongo-provisioning-operator.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "mongo-provisioning-operator.serviceAccountName" -}}
{{ include "mongo-provisioning-operator.fullname" . }}
{{- end }}

{{- define "mongo-provisioning-operator.image" -}}
{{- $tag := .Values.image.tag | default .Chart.AppVersion -}}
{{- printf "%s:%s" .Values.image.repository $tag -}}
{{- end }}

{{- define "mongo-provisioning-operator.webhookServiceName" -}}
{{ include "mongo-provisioning-operator.fullname" . }}-webhook
{{- end }}

{{- define "mongo-provisioning-operator.certificateName" -}}
{{ include "mongo-provisioning-operator.fullname" . }}-webhook-cert
{{- end }}
