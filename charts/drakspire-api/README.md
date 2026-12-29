# drakspire-api

![Version: 0.3.0-snapshot.2](https://img.shields.io/badge/Version-0.3.0--snapshot.2-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: 0.3.0-snapshot.2](https://img.shields.io/badge/AppVersion-0.3.0--snapshot.2-informational?style=flat-square)

Strictly read-only Jira Cloud task recommendation REST API (Go)

Production-ready Helm chart for deploying **Drakspire API** (the strictly read-only Jira Cloud task recommendation REST API) to Kubernetes, designed for both standalone installations and composition as a **dependency (subchart)** inside umbrella charts.

- **OCI Registry:** `oci://ghcr.io/drakonico/charts/drakspire-api`
- **Container Image:** `ghcr.io/drakonico/drakspire-api`
- **Kubernetes:** `>= 1.26.0`
- **Pod Security:** Restricted PSS defaults (non-root UID `10001`, read-only root filesystem, `drop: ["ALL"]`, `RuntimeDefault` seccomp, `automountServiceAccountToken: false`)

## Quick Start

### 1. Mock Mode (no Jira credentials required)

```bash
helm install drakspire-api oci://ghcr.io/drakonico/charts/drakspire-api \
  --namespace drakspire --create-namespace \
  --set jira.mode=mock
```

Or from a local checkout:

```bash
helm install drakspire-api ./charts/drakspire-api \
  --namespace drakspire --create-namespace \
  --set jira.mode=mock
```

Verify connectivity with the built-in Helm test hook:

```bash
helm test drakspire-api --namespace drakspire
```

### 2. Live Jira Cloud Mode (recommended: `existingSecret`)

Create a Kubernetes `Secret` (ideally synced via External Secrets Operator, Sealed Secrets, or Vault Agent Injector) using a **classic** Atlassian API token:

```bash
kubectl create secret generic drakspire-credentials \
  --namespace drakspire \
  --from-literal=JIRA_EMAIL="service-account@example.com" \
  --from-literal=JIRA_API_TOKEN="your-classic-atlassian-api-token"
```

Create a `my-values.yaml`:

```yaml
jira:
  mode: jira
  baseUrl: "https://your-domain.atlassian.net"
  existingSecret: drakspire-credentials

server:
  corsAllowedOrigin: "https://drakspire.internal.example.com"

config:
  values:
    team:
      total_capacity_hours: 160
      quota_window:
        type: weekly
      jira_group_id: ""
      members:
        - display_name: "Alex Rivera"
          account_id: "5b10ac8d82e05b22cc7d4ef5"
    jira:
      todo_statuses: ["To Do", "Ready for Dev"]
      in_progress_statuses: ["In Progress", "In Review"]
      done_statuses: ["Done", "Closed"]
      done_date_field: resolutiondate
      default_estimate_hours: 0
    categories:
      bau:
        priority: 1
        name: "Operations / BAU"
        max_capacity_percent: 20
        filters:
          critical_incidents:
            priority: 1
            name: "Critical Incidents"
            jira_filter_id: 10001
```

Install or upgrade:

```bash
helm upgrade --install drakspire-api oci://ghcr.io/drakonico/charts/drakspire-api \
  --namespace drakspire --create-namespace \
  -f my-values.yaml
```

Whenever `config.values`, `config.raw`, or inline `jira.*` Secret values change, the chart updates `checksum/config` / `checksum/secret` annotations on the Pod template to trigger a clean rolling restart.

## Using as a Dependency (Umbrella Chart)

All named templates are strictly prefixed with `drakspire-api.*` to avoid collisions when embedded in parent charts.

### 1. Declare the dependency in your parent `Chart.yaml`

```yaml
dependencies:
  - name: drakspire-api
    version: "0.3.0-snapshot.2"
    repository: "oci://ghcr.io/drakonico/charts"
    # Optional alias or feature flag:
    # alias: jira-recommender
    # condition: drakspire-api.enabled
```

### 2. Pass `global.*` and subchart values in your parent `values.yaml`

```yaml
global:
  imageRegistry: registry.internal.example.com
  imagePullSecrets:
    - regcred
  commonLabels:
    app.kubernetes.io/part-of: drakspire
  commonAnnotations:
    team.example.com/owner: platform

drakspire-api:
  jira:
    mode: jira
    baseUrl: "https://your-domain.atlassian.net"
    existingSecret: platform-jira-creds
  config:
    existingConfigMap: platform-drakspire-config
  ingress:
    enabled: false
  httpRoute:
    enabled: true
    parentRefs:
      - name: shared-gateway
        namespace: gateway-system
        sectionName: https
    hostnames:
      - drakspire-api.internal.example.com
    # Optional: omit backendRefs to target this chart's Service automatically.
    rules:
      - matches:
          - path:
              type: PathPrefix
              value: /
  networkPolicy:
    enabled: true
    ingressFrom:
      - podSelector:
          matchLabels:
            app.kubernetes.io/name: drakspire-web
```

### 3. Extension Points for Parent Charts

| Hook | Purpose |
| --- | --- |
| `global.imageRegistry`, `global.imagePullSecrets`, `global.commonLabels`, `global.commonAnnotations` | Shared across all subcharts in an umbrella release. |
| `nameOverride`, `fullnameOverride`, `namespaceOverride` | Control generated resource names and target namespace. |
| `jira.existingSecret` + `jira.secretKeys.{email,apiToken,baseUrl}` | Reuse any external or parent-managed Secret layout. |
| `config.existingConfigMap` / `config.raw` / `config.values` | Supply `config.yaml` via parent ConfigMap, verbatim YAML string, or structured map. |
| `httpRoute` | Expose the API via Kubernetes Gateway API `HTTPRoute` (`gateway.networking.k8s.io/v1`) with `tpl`-enabled `parentRefs`, `hostnames`, `matches`, `filters`, and auto-wired or custom `backendRefs`. |
| `extraEnv`, `extraEnvFrom`, `extraVolumes`, `extraVolumeMounts` | Inject extra env vars (rendered with `tpl`), secrets, or sidecar configs. |
| `initContainers`, `extraContainers` | Attach init steps or sidecars (rendered with `tpl`). |
| `extraObjects` | Render arbitrary extra Kubernetes manifests (e.g. `ExternalSecret`, `ServiceMonitor`, `VirtualService`) via `tpl`. |
| `networkPolicy.ingressFrom`, `extraIngress`, `extraEgress` | Allow traffic from companion frontend pods or internal proxies. |

### 4. Reusable Template Helpers

Parent charts can call these helpers directly:

- `{{ include "drakspire-api.fullname" .Subcharts.<alias> }}` — resolved resource name.
- `{{ include "drakspire-api.serviceName" . }}` — Service name.
- `{{ include "drakspire-api.serviceUrl" . }}` — cluster-internal URL (`http://<svc>.<ns>.svc.<clusterDomain>:<port>`).
- `{{ include "drakspire-api.image" . }}` — resolved container image reference (honoring `global.imageRegistry` and `image.digest`).
- `{{ include "drakspire-api.labels" . }}` — standard labels merged with `global.commonLabels` and `commonLabels`.
- `{{ include "drakspire-api.tplValue" (dict "value" . "context" $) }}` — renders strings or YAML structures through `tpl`.

## Security Note

This API has **no built-in user login or API authentication**. Restrict access via private Ingress, VPN, SSO/OAuth2 Proxy, or `networkPolicy.ingressFrom`, and pin `server.corsAllowedOrigin` to your exact frontend origin.

## Requirements

Kubernetes: `>=1.26.0-0`

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| affinity | object | `{}` | Pod affinity/anti-affinity rules. |
| autoscaling.behavior | object | `{}` | Optional HPA scaling behavior policy. |
| autoscaling.enabled | bool | `false` | Enable HorizontalPodAutoscaler (autoscaling/v2). |
| autoscaling.maxReplicas | int | `5` | Maximum replica count. |
| autoscaling.minReplicas | int | `2` | Minimum replica count. |
| autoscaling.targetCPUUtilizationPercentage | int | `80` | Target average CPU utilization percentage (set null to disable). |
| autoscaling.targetMemoryUtilizationPercentage | string | `nil` | Target average memory utilization percentage (set null to disable). |
| clusterDomain | string | `"cluster.local"` | Kubernetes cluster DNS domain (used for internal FQDN generation in helpers). |
| commonAnnotations | object | `{}` | Extra annotations applied to all resources rendered by this chart. |
| commonLabels | object | `{}` | Extra labels applied to all resources rendered by this chart. |
| config.configMapKey | string | `"config.yaml"` | Key inside the ConfigMap holding the YAML file content. |
| config.existingConfigMap | string | `""` | Name of an existing ConfigMap holding the YAML configuration file. When set, the chart does not create a ConfigMap. |
| config.mountPath | string | `"/config"` | Directory where the configuration file is mounted read-only. |
| config.raw | string | `""` | Raw YAML string written verbatim into the chart-managed ConfigMap. Takes precedence over config.values when non-empty. |
| config.values | object | `{}` | Structured config.yaml map serialized to YAML in the chart-managed ConfigMap. Ignored when config.existingConfigMap or config.raw is set. |
| dnsConfig | object | `{}` | Pod DNS configuration. |
| dnsPolicy | string | `""` | Pod DNS policy. |
| extraContainers | list | `[]` | Sidecar/extra containers added to the Pod spec. |
| extraEnv | list | `[]` | Extra environment variables appended to the main container (supports tpl on strings). |
| extraEnvFrom | list | `[]` | Extra envFrom entries (ConfigMaps/Secrets) appended to the main container. |
| extraObjects | list | `[]` | Extra arbitrary Kubernetes manifests rendered alongside the chart (supports tpl). |
| extraVolumeMounts | list | `[]` | Extra volumeMounts appended to the main container. |
| extraVolumes | list | `[]` | Extra volumes appended to the Pod spec. |
| fullnameOverride | string | `""` | Fully override the generated release/resource name. |
| global | object | `{"commonAnnotations":{},"commonLabels":{},"imagePullSecrets":[],"imageRegistry":""}` | Global parameters shared across umbrella charts and subcharts. |
| global.commonAnnotations | object | `{}` | Annotations added to every resource created by this chart. |
| global.commonLabels | object | `{}` | Labels added to every resource created by this chart. |
| global.imagePullSecrets | list | `[]` | Global image pull secrets (string names or {name: ...} objects). |
| global.imageRegistry | string | `""` | Global container image registry override (takes precedence over image.registry). |
| hostAliases | list | `[]` | Extra /etc/hosts entries. |
| httpRoute.annotations | object | `{}` | Extra annotations on the HTTPRoute (values are rendered via tpl). |
| httpRoute.enabled | bool | `false` | Enable Gateway API HTTPRoute (`gateway.networking.k8s.io/v1`) resource creation. |
| httpRoute.hostnames | list | `[]` | Hostnames matched by the HTTPRoute (supports tpl). |
| httpRoute.labels | object | `{}` | Extra labels on the HTTPRoute. |
| httpRoute.parentRefs | list | `[]` | Gateway API parentRefs attaching this route to one or more Gateways (supports tpl). |
| httpRoute.rules | list | See `values.yaml` | HTTPRoute rules. When backendRefs is omitted from a rule, it defaults to this chart's Service and service.port. |
| image.digest | string | `""` | Optional image digest (e.g. sha256:...). Overrides tag when set. |
| image.pullPolicy | string | `"IfNotPresent"` | Container image pull policy. |
| image.registry | string | `"ghcr.io"` | Container image registry. |
| image.repository | string | `"drakonico/drakspire-api"` | Container image repository (without registry). |
| image.tag | string | `""` | Container image tag (defaults to Chart.appVersion when empty). |
| imagePullSecrets | list | `[]` | Image pull secrets for private registries (string names or {name: ...} objects). |
| ingress.annotations | object | `{}` | Ingress annotations (values are rendered via tpl). |
| ingress.className | string | `""` | IngressClass name (e.g. nginx, traefik, alb). |
| ingress.enabled | bool | `false` | Enable Ingress resource creation. |
| ingress.hosts | list | See `values.yaml` | List of Ingress host rules. |
| ingress.tls | list | `[]` | Ingress TLS configuration. |
| initContainers | list | `[]` | Init containers added to the Pod spec. |
| jira.apiToken | string | `""` | Inline classic Atlassian API token (used only when existingSecret is empty). Prefer existingSecret for production. |
| jira.baseUrl | string | `""` | Jira Cloud site URL (e.g. https://your-domain.atlassian.net). Optional in mock mode or when provided via existingSecret (secretKeys.baseUrl) / extraEnvFrom. |
| jira.email | string | `""` | Inline Jira service account email (used only when existingSecret is empty). Prefer existingSecret (e.g. External Secrets Operator / Sealed Secrets) for production. |
| jira.existingSecret | string | `""` | Name of an existing Secret containing Jira credentials (recommended for production). When set, the chart does not create a Secret. |
| jira.mode | string | `"jira"` | Operating mode: "jira" (live read-only Jira Cloud) or "mock" (in-memory demo data). |
| jira.secretKeys | object | `{"apiToken":"JIRA_API_TOKEN","baseUrl":"","email":"JIRA_EMAIL"}` | Keys inside existingSecret (or the chart-managed Secret). |
| jira.secretKeys.baseUrl | string | `""` | Optional key for JIRA_BASE_URL. When non-empty and jira.baseUrl is empty, JIRA_BASE_URL is sourced from secretKeyRef. |
| lifecycle | object | `{}` | Container lifecycle hooks. |
| livenessProbe | object | See `values.yaml` | Liveness probe targeting GET /api/health. |
| logging.level | string | `"info"` | Minimum ECS 8.11 JSON log level: debug, info, warn (or warning), error. |
| nameOverride | string | `""` | Partially override the chart name. |
| namespaceOverride | string | `""` | Override the target namespace (defaults to .Release.Namespace). |
| networkPolicy.allowJiraEgress | bool | `true` | Allow outbound TCP/443 traffic (required for Jira Cloud REST API v3). |
| networkPolicy.enabled | bool | `false` | Enable NetworkPolicy restricting ingress and egress traffic. |
| networkPolicy.extraEgress | list | `[]` | Additional raw NetworkPolicy egress rules. |
| networkPolicy.extraIngress | list | `[]` | Additional raw NetworkPolicy ingress rules. |
| networkPolicy.ingressFrom | list | `[]` | List of NetworkPolicyPeer entries allowed to reach server.port. |
| nodeSelector | object | `{}` | Node selector labels. |
| podAnnotations | object | `{}` | Extra annotations applied to Deployment pods. |
| podDisruptionBudget.enabled | bool | `false` | Enable PodDisruptionBudget (policy/v1). |
| podDisruptionBudget.maxUnavailable | string | `nil` | Maximum unavailable pods (integer or percentage string). Takes precedence over minAvailable if set. |
| podDisruptionBudget.minAvailable | int | `1` | Minimum available pods (integer or percentage string). |
| podLabels | object | `{}` | Extra labels applied to Deployment pods. |
| podSecurityContext | object | See `values.yaml` | Pod-level security context (compatible with Kubernetes Restricted Pod Security Standard). |
| priorityClassName | string | `""` | Pod PriorityClass name. |
| readinessProbe | object | See `values.yaml` | Readiness probe targeting GET /api/health. |
| replicaCount | int | `1` | Number of pod replicas (ignored when autoscaling.enabled is true). |
| resources | object | See `values.yaml` | Container CPU and memory requests/limits. |
| revisionHistoryLimit | int | `10` | Number of old ReplicaSets to retain for rollback. |
| runtimeClassName | string | `""` | Pod RuntimeClass name. |
| securityContext | object | See `values.yaml` | Container-level security context (compatible with Kubernetes Restricted Pod Security Standard). |
| server.corsAllowedOrigin | string | `"http://localhost:4321,http://127.0.0.1:4321"` | Single origin, comma-separated browser origins, or "*". |
| server.port | int | `8080` | TCP port the Go HTTP server listens on. |
| service.annotations | object | `{}` | Extra annotations on the Service. |
| service.clusterIP | string | `""` | Optional static clusterIP (use "None" for headless Service). |
| service.labels | object | `{}` | Extra labels on the Service. |
| service.nodePort | string | `nil` | Static NodePort when service.type is NodePort or LoadBalancer. |
| service.port | int | `8080` | Kubernetes Service port. |
| service.sessionAffinity | string | `"None"` | Service session affinity ("None" or "ClientIP"). |
| service.type | string | `"ClusterIP"` | Kubernetes Service type. |
| serviceAccount.annotations | object | `{}` | Annotations to add to the ServiceAccount (e.g. IRSA / Workload Identity). |
| serviceAccount.automountServiceAccountToken | bool | `false` | Mount the Kubernetes API token into pods (not needed by drakspire-api). |
| serviceAccount.create | bool | `true` | Create a dedicated ServiceAccount for the workload. |
| serviceAccount.name | string | `""` | Explicit ServiceAccount name (generated from fullname when empty and create is true). |
| startupProbe | object | See `values.yaml` | Startup probe targeting GET /api/health. |
| terminationGracePeriodSeconds | int | `30` | Pod termination grace period in seconds. |
| tests.enabled | bool | `true` | Enable Helm connection test pod (helm test). |
| tests.image.pullPolicy | string | `"IfNotPresent"` | Test container pull policy. |
| tests.image.registry | string | `"docker.io"` | Test container image registry. |
| tests.image.repository | string | `"library/busybox"` | Test container image repository. |
| tests.image.tag | string | `"1.37.0"` | Test container image tag. |
| tolerations | list | `[]` | Pod tolerations. |
| topologySpreadConstraints | list | `[]` | Pod topology spread constraints. |
| updateStrategy | object | See `values.yaml` | Deployment update strategy. |

## Maintainers

| Name | Email | Url |
| ---- | ------ | --- |
| Drakonico |  | <https://github.com/drakonico> |
