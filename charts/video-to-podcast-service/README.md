# video-to-podcast-service

![Version: 1.10.0](https://img.shields.io/badge/Version-1.10.0-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: 1.10.0](https://img.shields.io/badge/AppVersion-1.10.0-informational?style=flat-square)

Service for converting videos to podcast feeds

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| affinity | object | `{}` |  |
| api | object | `{"image":{"pullPolicy":"IfNotPresent","repository":"ghcr.io/jo-hoe/video-to-podcast-service","tag":""},"podDisruptionBudget":{"enabled":false,"maxUnavailable":"","minAvailable":1},"replicaCount":1,"service":{"enabled":true,"port":8081,"targetPort":8080,"type":"LoadBalancer"}}` | API component (cmd/server). NOTE: the API must stay single-replica. It owns a ReadWriteOnce data PVC and an embedded SQLite database; running multiple replicas would cause PVC-attach conflicts and DB corruption. To scale the API horizontally you would need a ReadWriteMany volume (or object storage) for media and an external shared database instead of SQLite — out of scope for this chart today. |
| cookies.cookieContent | string | `""` | Base64 encoded content of the YouTube cookies file (optional) If provided, a secret will be automatically created with this content Example: cookieContent: "BASE64_ENCODED_COOKIE_STRING" |
| cookies.cookiePath | string | `"/app/data/cookies/youtube-cookies.txt"` | Path is relative to the mount point in the container |
| cookies.enabled | bool | `false` |  |
| cookies.secretName | string | `""` | Secret name containing the cookies file (optional) If provided, will use the existing secret instead of creating one Note: secretName takes precedence over cookieContent |
| database.connectionString | string | `"file:/app/data/database/video-to-podcast-service.db"` |  |
| database.driver | string | `"sqlite3"` |  |
| fullnameOverride | string | `""` |  |
| imagePullSecrets | list | `[]` |  |
| ingress.annotations | object | `{}` |  |
| ingress.className | string | `""` |  |
| ingress.enabled | bool | `false` |  |
| ingress.hosts[0].host | string | `"video-to-podcast.local"` |  |
| ingress.hosts[0].paths[0].path | string | `"/v1"` |  |
| ingress.hosts[0].paths[0].pathType | string | `"Prefix"` |  |
| ingress.hosts[0].paths[0].service | string | `"api"` |  |
| ingress.hosts[0].paths[1].path | string | `"/health"` |  |
| ingress.hosts[0].paths[1].pathType | string | `"Prefix"` |  |
| ingress.hosts[0].paths[1].service | string | `"api"` |  |
| ingress.hosts[0].paths[2].path | string | `"/"` |  |
| ingress.hosts[0].paths[2].pathType | string | `"Prefix"` |  |
| ingress.hosts[0].paths[2].service | string | `"ui"` |  |
| ingress.tls | list | `[]` |  |
| livenessProbe | object | `{"failureThreshold":3,"httpGet":{"path":"/health","port":"http"},"initialDelaySeconds":30,"periodSeconds":10,"timeoutSeconds":5}` | Liveness probe for the API container. |
| logLevel | string | `"info"` |  |
| media | object | `{"allowPartialDownloads":true,"maxParallelDownloads":1,"maxParallelProcessing":1,"mediaPath":"/app/data/resources/media","tempPath":"/app/data/resources/temp"}` | Media configuration (API component only) |
| nameOverride | string | `""` |  |
| nodeSelector | object | `{}` |  |
| persistence.accessMode | string | `"ReadWriteOnce"` | Access mode for the persistent volume |
| persistence.annotations | object | `{}` | Annotations for the PVC |
| persistence.enabled | bool | `false` | WARNING: Without persistence, all data (database, media files, cookies) will be lost on pod restart! |
| persistence.existingClaim | string | `""` | Existing claim name if you want to use an existing PVC |
| persistence.size | string | `"10Gi"` | Size of the persistent volume |
| persistence.storageClass | string | `""` | Storage class for the persistent volume |
| podAnnotations | object | `{}` |  |
| podLabels | object | `{}` |  |
| podSecurityContext.fsGroup | int | `1000` |  |
| publicBaseURL | string | `""` | Public base URL the API uses to build absolute links (RSS feed + audio URLs) that are rendered in the UI and handed to podcast clients. This MUST be the externally-reachable URL (the ingress host with its TLS scheme), because the UI fetches the item list from the API server-side (in-cluster) and the API can no longer infer the public host from that request's headers. If left empty and ingress is enabled, it defaults to https://<first ingress host>. Set explicitly for any non-ingress exposure. |
| readinessProbe | object | `{"failureThreshold":3,"httpGet":{"path":"/health","port":"http"},"initialDelaySeconds":10,"periodSeconds":5,"timeoutSeconds":3}` | Readiness probe for the API container. |
| resources | object | `{"limits":{"cpu":"1000m","memory":"1Gi"},"requests":{"cpu":"100m","memory":"256Mi"}}` | Resources for the API container. |
| resources.limits | object | `{"cpu":"1000m","memory":"1Gi"}` | We usually recommend not to specify default resources and to leave this as a conscious choice for the user. This also increases chances charts run on environments with little resources, such as Minikube. If you do want to specify resources, uncomment the following lines, adjust them as necessary, and remove the curly braces after 'resources:'. |
| securityContext.capabilities.drop[0] | string | `"ALL"` |  |
| securityContext.readOnlyRootFilesystem | bool | `false` |  |
| securityContext.runAsNonRoot | bool | `true` |  |
| securityContext.runAsUser | int | `1000` |  |
| serviceAccount.annotations | object | `{}` | Annotations to add to the service account |
| serviceAccount.automount | bool | `true` | Automatically mount a ServiceAccount's API credentials? |
| serviceAccount.create | bool | `true` | Specifies whether a service account should be created |
| serviceAccount.name | string | `""` | The name of the service account to use. If not set and create is true, a name is generated using the fullname template |
| tolerations | list | `[]` |  |
| ui | object | `{"image":{"pullPolicy":"IfNotPresent","repository":"ghcr.io/jo-hoe/video-to-podcast-service-ui","tag":""},"livenessProbe":{"failureThreshold":3,"httpGet":{"path":"/healthz","port":"http"},"initialDelaySeconds":15,"periodSeconds":10,"timeoutSeconds":5},"podDisruptionBudget":{"enabled":false,"maxUnavailable":"","minAvailable":1},"readinessProbe":{"failureThreshold":3,"httpGet":{"path":"/healthz","port":"http"},"initialDelaySeconds":5,"periodSeconds":5,"timeoutSeconds":3},"replicaCount":1,"resources":{"limits":{"cpu":"200m","memory":"128Mi"},"requests":{"cpu":"50m","memory":"64Mi"}},"securityContext":{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"readOnlyRootFilesystem":true,"runAsNonRoot":true,"runAsUser":65532},"service":{"enabled":true,"port":8082,"targetPort":8080,"type":"ClusterIP"}}` | UI component (cmd/ui). Minimal: a stateless HTTP client of the API. |
| ytDlp | object | `{"binaryPvc":{"size":"128Mi","storageClass":""},"poTokenSidecar":{"enabled":true,"image":{"pullPolicy":"IfNotPresent","repository":"brainicism/bgutil-ytdlp-pot-provider","tag":"latest"},"resources":{"limits":{"cpu":"200m","memory":"256Mi"},"requests":{"cpu":"50m","memory":"128Mi"}}},"updateToNightly":false,"verbose":false}` | yt-dlp configuration (API component only) |
| ytDlp.binaryPvc | object | `{"size":"128Mi","storageClass":""}` | PVC used by the initContainer to store the yt-dlp binary. A separate small PVC avoids coupling the binary to the app data volume. The PVC is not a cache — it is a handoff mechanism between the initContainer (runs as root, writes the binary) and the main container (reads it as appuser). The initContainer re-downloads on every pod start, so a pod restart always picks up the latest build in the selected channel. This is intentional: when updateToNightly is true a restart is the mechanism to get a newer nightly. |
| ytDlp.poTokenSidecar | object | `{"enabled":true,"image":{"pullPolicy":"IfNotPresent","repository":"brainicism/bgutil-ytdlp-pot-provider","tag":"latest"},"resources":{"limits":{"cpu":"200m","memory":"256Mi"},"requests":{"cpu":"50m","memory":"128Mi"}}}` | PO token sidecar configuration. The bgutil-ytdlp-pot-provider HTTP server runs as a sidecar container and automatically supplies Proof-of-Origin tokens to yt-dlp, which makes traffic appear more legitimate to YouTube and reduces 403 errors.  Failure behavior (by design): - Sidecar crash: K8s restarts it via the liveness probe. While it is down   the bgutil plugin raises PoTokenProviderRejectedRequest (not a hard error)   so yt-dlp continues without a PO token — same behavior as without sidecar. - Invalid tokens (e.g. YouTube updates Botguard): downloads may 403, same as   without the sidecar. Use updateToNightly as the first mitigation lever. - Plugin goes unmaintained: graceful degradation as above. No hard dependency. |
| ytDlp.poTokenSidecar.enabled | bool | `true` | Enable the sidecar container that provides PO tokens to yt-dlp. |
| ytDlp.updateToNightly | bool | `false` | Pull the nightly build of yt-dlp instead of the version baked into the image. The initContainer runs as root and writes the binary to a dedicated PVC that is mounted read-only by the main container, so appuser never needs write access. Enable when the stable release is broken and a nightly fix is already available. |
| ytDlp.verbose | bool | `false` | Enable verbose yt-dlp output in logs (includes PO token and plugin debug lines). Useful for diagnosing download failures. Keep false in production to reduce log noise. |

----------------------------------------------
Autogenerated from chart metadata using [helm-docs v1.16.1](https://github.com/norwoodj/helm-docs/releases/v1.16.1)
