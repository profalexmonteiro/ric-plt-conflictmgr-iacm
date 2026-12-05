{{- define "conflictmgr.ns" -}}{{ .Release.Namespace }}{{- end -}}
{{- define "conflictmgr.app" -}}{{ .Release.Namespace }}-conflictmgr{{- end -}}
{{- define "conflictmgr.labels" -}}
app: {{ include "conflictmgr.app" . }}
chart: {{ .Chart.Name }}-{{ .Chart.Version | replace "+" "_" }}
release: {{ .Release.Name }}
heritage: {{ .Release.Service }}
{{- end -}}
