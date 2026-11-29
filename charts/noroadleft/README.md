# noroadleft

![Version: 0.1.0](https://img.shields.io/badge/Version-0.1.0-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: 0.1.0](https://img.shields.io/badge/AppVersion-0.1.0-informational?style=flat-square)

Deploy the NoRoadLeft API and its single-instance CloudNativePG database.

**Homepage:** <https://github.com/kubis/no-road-left>

## Maintainers

| Name | Email | Url |
| ---- | ------ | --- |
| kubis |  |  |

## Source Code

* <https://github.com/kubis/no-road-left>

## Requirements

Kubernetes: `>=1.29.0-0`

| Repository | Name | Version |
|------------|------|---------|
| https://cloudnative-pg.github.io/charts | cloudnative-pg | 0.29.0 |

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| affinity | object | `{}` | Affinity rules for the API Pod. |
| cnpg.enabled | bool | `true` | Install the CloudNativePG operator dependency with this release. |
| cnpg.imagePullSecrets | list | `[]` | Image pull Secrets for CloudNativePG. Set this separately because CNPG does not inherit `global.imagePullSecrets`. |
| database.existingSecret | string | `""` | Existing Secret containing `username` and `password` for CNPG bootstrap and the API. |
| database.instances | int | `1` | Number of PostgreSQL instances. This chart supports one instance on a single host. |
| database.monitoring.enabled | bool | `false` | Create a CNPG PodMonitor. Requires the Prometheus Operator CRDs. |
| database.name | string | `"noroadleft"` | Database created during CNPG bootstrap. |
| database.owner | string | `"noroadleft"` | Database role created during CNPG bootstrap. It must match the username in `existingSecret`. |
| database.resources.limits.memory | string | `"1Gi"` | Memory limit for the PostgreSQL instance. |
| database.resources.requests.cpu | string | `"250m"` | CPU requested by the PostgreSQL instance. |
| database.resources.requests.memory | string | `"512Mi"` | Memory requested by the PostgreSQL instance. |
| database.storage.size | string | `"10Gi"` | Persistent volume size for PostgreSQL data. |
| database.storage.storageClass | string | `""` | StorageClass for PostgreSQL data. Empty uses the cluster default. |
| garmin.existingSecret | string | `""` | Existing Secret containing GARMIN_CLIENT_ID and GARMIN_CLIENT_SECRET. Empty disables Garmin account linking. |
| garmin.redirectURI | string | `""` | Registered HTTPS Garmin OAuth callback URL. Required when garmin.existingSecret is set. |
| gateway.annotations | object | `{}` | Annotations added to the HTTPRoute. |
| gateway.enabled | bool | `false` | Create an HTTPRoute attached to an externally managed Gateway. |
| gateway.hostnames | list | `[]` | Hostnames accepted by the HTTPRoute. Required when enabled. |
| gateway.parentRefs | list | `[]` | Gateway parent references. Each item needs `name`; `namespace` and `sectionName` are optional. |
| gateway.path | string | `"/"` | Path prefix matched by the HTTPRoute. |
| geoRefresh.areas | list | `[{"boundaryIdProperty":"CRA_NO","boundaryNameProperty":"GEN_ALIAS","boundaryURL":"https://services.arcgis.com/ZOyb2t4B0UYuYNYH/arcgis/rest/services/Community_Reporting_Areas_ACS5Y10/FeatureServer/0/query?where=1%3D1&outFields=*&outSR=4326&f=geojson","roadURL":"https://download.bbbike.org/osm/bbbike/Seattle/Seattle.osm.pbf","slug":"seattle"}]` | Area sources and the GeoJSON properties used for boundary IDs and names. |
| geoRefresh.enabled | bool | `true` | Run the weekly geographic dataset refresh CronJob. |
| geoRefresh.existingClaim | string | `""` | Existing writable PVC for candidate snapshots. Empty provisions a claim. |
| geoRefresh.image | string | `""` | Fully qualified refresh image. Empty uses the API repository with a -geo-refresh suffix and the API tag. |
| geoRefresh.schedule | string | `"0 4 * * 1"` | Cron schedule, evaluated in UTC. |
| geoRefresh.storageSize | string | `"2Gi"` | Storage request for the provisioned refresh claim. |
| global.image.registry | string | `"ghcr.io"` | Container registry for the NoRoadLeft API image. |
| global.imagePullSecrets | list | `[]` | Image pull Secrets used by the NoRoadLeft API Pod. |
| googleAuth.existingSecret | string | `"noroadleft-google-oauth"` | Existing Secret containing required GOOGLE_OAUTH_CLIENT_ID. |
| image.pullPolicy | string | `"Always"` | Kubernetes image pull policy. |
| image.repository | string | `"replace-me/noroadleft"` | OCI repository path, without the registry. Replace the placeholder with your GHCR namespace. |
| image.tag | string | `""` | Immutable image tag, or a digest beginning with `@sha256:`. Never use `latest`. |
| imagePullSecrets | list | `[]` | Additional image pull Secrets for the NoRoadLeft API Pod. |
| nodeSelector | object | `{}` | Node selector for the API Pod. |
| podAnnotations | object | `{}` | Annotations added to the API Pod. |
| podLabels | object | `{}` | Labels added to the API Pod. |
| resources.limits.cpu | string | `"500m"` | CPU limit for the API container. |
| resources.limits.memory | string | `"512Mi"` | Memory limit for the API container. |
| resources.requests.cpu | string | `"100m"` | CPU requested by the API container. |
| resources.requests.memory | string | `"256Mi"` | Memory requested by the API container. |
| service.port | int | `8080` | Service port exposed by the API. |
| service.type | string | `"ClusterIP"` | Kubernetes Service type for the API. |
| serviceAccount.annotations | object | `{}` | Annotations for the API service account. |
| serviceAccount.create | bool | `true` | Create a dedicated service account for the API Pod. |
| serviceAccount.name | string | `""` | Existing service account name. Required when `serviceAccount.create` is false. |
| tolerations | list | `[]` | Tolerations for the API Pod. |
| web.image.pullPolicy | string | `"Always"` | Kubernetes image pull policy for the frontend. |
| web.image.repository | string | `"replace-me/noroadleft-web"` | OCI repository path for the frontend, without the registry. |
| web.image.tag | string | `""` | Immutable frontend image tag, or a digest beginning with `@sha256:`. |
