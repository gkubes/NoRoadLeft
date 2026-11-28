{{- define "noroadleft.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "noroadleft.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name (include "noroadleft.name" .) | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}

{{- define "noroadleft.databaseClusterName" -}}
{{- .Release.Name }}-pg
{{- end }}

{{- define "noroadleft.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | quote }}
app.kubernetes.io/name: {{ include "noroadleft.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- define "noroadleft.selectorLabels" -}}
app.kubernetes.io/name: {{ include "noroadleft.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "noroadleft.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (printf "%s-api" (include "noroadleft.fullname" .) | trunc 63 | trimSuffix "-") .Values.serviceAccount.name }}
{{- else }}
{{- required "serviceAccount.name is required when serviceAccount.create is false" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{- define "noroadleft.imageRepository" -}}
{{- $repository := required "image.repository is required" .Values.image.repository -}}
{{- $registry := trimSuffix "/" .Values.global.image.registry -}}
{{- if $registry -}}
{{- printf "%s/%s" $registry $repository -}}
{{- else -}}
{{- $repository -}}
{{- end -}}
{{- end }}

{{- define "noroadleft.webName" -}}
{{- printf "%s-web" (include "noroadleft.fullname" . | trunc 59 | trimSuffix "-") }}
{{- end }}

{{- define "noroadleft.webSelectorLabels" -}}
app.kubernetes.io/name: {{ include "noroadleft.webName" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}
