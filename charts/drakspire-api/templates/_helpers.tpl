{{/*
Expand the name of the chart.
*/}}
{{- define "drakspire-api.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Create a default fully qualified app name.
Truncated at 63 chars because some Kubernetes name fields are limited to this.
*/}}
{{- define "drakspire-api.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Allow overriding the target namespace (useful for umbrella charts).
*/}}
{{- define "drakspire-api.namespace" -}}
{{- default .Release.Namespace .Values.namespaceOverride -}}
{{- end -}}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "drakspire-api.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Selector labels.
*/}}
{{- define "drakspire-api.selectorLabels" -}}
app.kubernetes.io/name: {{ include "drakspire-api.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
Common labels merged with global.commonLabels and commonLabels.
*/}}
{{- define "drakspire-api.labels" -}}
helm.sh/chart: {{ include "drakspire-api.chart" . }}
{{ include "drakspire-api.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- with .Values.global }}
{{- with .commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end }}
{{- with .Values.commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{/*
Common annotations merged from global.commonAnnotations and commonAnnotations.
*/}}
{{- define "drakspire-api.annotations" -}}
{{- $annotations := dict -}}
{{- if and .Values.global .Values.global.commonAnnotations -}}
{{- $annotations = merge $annotations .Values.global.commonAnnotations -}}
{{- end -}}
{{- if .Values.commonAnnotations -}}
{{- $annotations = merge $annotations .Values.commonAnnotations -}}
{{- end -}}
{{- if $annotations -}}
{{ toYaml $annotations }}
{{- end -}}
{{- end -}}

{{/*
Create the name of the service account to use.
*/}}
{{- define "drakspire-api.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "drakspire-api.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/*
Service name helper (useful for parent/umbrella charts referencing this subchart).
*/}}
{{- define "drakspire-api.serviceName" -}}
{{- include "drakspire-api.fullname" . -}}
{{- end -}}

{{/*
Internal cluster DNS URL for the API Service (useful for companion frontend subcharts).
*/}}
{{- define "drakspire-api.serviceUrl" -}}
{{- printf "http://%s.%s.svc.%s:%v" (include "drakspire-api.serviceName" .) (include "drakspire-api.namespace" .) (.Values.clusterDomain | default "cluster.local") .Values.service.port -}}
{{- end -}}

{{/*
Render the container image reference, honoring global.imageRegistry and image.digest.
*/}}
{{- define "drakspire-api.image" -}}
{{- $registry := .Values.image.registry -}}
{{- if and .Values.global .Values.global.imageRegistry -}}
{{- $registry = .Values.global.imageRegistry -}}
{{- end -}}
{{- $repository := .Values.image.repository -}}
{{- $ref := $repository -}}
{{- if $registry -}}
{{- $ref = printf "%s/%s" (trimSuffix "/" $registry) (trimPrefix "/" $repository) -}}
{{- end -}}
{{- if .Values.image.digest -}}
{{- printf "%s@%s" $ref .Values.image.digest -}}
{{- else -}}
{{- $tag := .Values.image.tag | default .Chart.AppVersion -}}
{{- printf "%s:%s" $ref $tag -}}
{{- end -}}
{{- end -}}

{{/*
Render deduplicated imagePullSecrets merged from global.imagePullSecrets and imagePullSecrets.
Accepts both string names and {name: ...} objects.
*/}}
{{- define "drakspire-api.imagePullSecrets" -}}
{{- $seen := dict -}}
{{- $merged := list -}}
{{- $sources := list -}}
{{- if and .Values.global .Values.global.imagePullSecrets -}}
{{- $sources = concat $sources .Values.global.imagePullSecrets -}}
{{- end -}}
{{- if .Values.imagePullSecrets -}}
{{- $sources = concat $sources .Values.imagePullSecrets -}}
{{- end -}}
{{- range $item := $sources -}}
{{- $name := "" -}}
{{- if kindIs "map" $item -}}
{{- $name = get $item "name" -}}
{{- else -}}
{{- $name = printf "%v" $item -}}
{{- end -}}
{{- if and $name (not (hasKey $seen $name)) -}}
{{- $_ := set $seen $name true -}}
{{- $merged = append $merged (dict "name" $name) -}}
{{- end -}}
{{- end -}}
{{- if $merged -}}
{{ toYaml $merged }}
{{- end -}}
{{- end -}}

{{/*
Determine whether the chart-managed ConfigMap should be created.
*/}}
{{- define "drakspire-api.createConfigMap" -}}
{{- if and (not .Values.config.existingConfigMap) (or .Values.config.raw (gt (len .Values.config.values) 0)) -}}
true
{{- end -}}
{{- end -}}

{{/*
Determine whether any configuration ConfigMap will be mounted.
*/}}
{{- define "drakspire-api.hasConfig" -}}
{{- if or .Values.config.existingConfigMap (include "drakspire-api.createConfigMap" .) -}}
true
{{- end -}}
{{- end -}}

{{/*
Name of the ConfigMap mounted for config.yaml.
*/}}
{{- define "drakspire-api.configMapName" -}}
{{- if .Values.config.existingConfigMap -}}
{{- .Values.config.existingConfigMap -}}
{{- else -}}
{{- printf "%s-config" (include "drakspire-api.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/*
Determine whether the chart-managed Secret should be created.
*/}}
{{- define "drakspire-api.createSecret" -}}
{{- if and (not .Values.jira.existingSecret) (or .Values.jira.email .Values.jira.apiToken) -}}
true
{{- end -}}
{{- end -}}

{{/*
Name of the Secret used for Jira credentials.
*/}}
{{- define "drakspire-api.secretName" -}}
{{- if .Values.jira.existingSecret -}}
{{- .Values.jira.existingSecret -}}
{{- else -}}
{{- printf "%s-jira" (include "drakspire-api.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/*
Render a value that may contain Helm template syntax.
Usage: {{ include "drakspire-api.tplValue" (dict "value" .Values.path.to.the.Value "context" $) }}
*/}}
{{- define "drakspire-api.tplValue" -}}
{{- if typeIs "string" .value -}}
{{- tpl .value .context -}}
{{- else -}}
{{- tpl (.value | toYaml) .context -}}
{{- end -}}
{{- end -}}
