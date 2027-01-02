# gerrit-operator

![Version: 2.29.0-SNAPSHOT](https://img.shields.io/badge/Version-2.29.0--SNAPSHOT-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: 2.29.0-SNAPSHOT](https://img.shields.io/badge/AppVersion-2.29.0--SNAPSHOT-informational?style=flat-square)

A Helm chart for KubeRocketCI Gerrit Operator

**Homepage:** <https://docs.kuberocketci.io/>

## Maintainers

| Name | Email | Url |
| ---- | ------ | --- |
| epmd-edp | <SupportEPMD-EDP@epam.com> | <https://solutionshub.epam.com/solution/kuberocketci> |
| sergk |  | <https://github.com/SergK> |

## Source Code

* <https://github.com/epam/edp-gerrit-operator>

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| affinity | object | `{}` |  |
| annotations | object | `{}` |  |
| gerrit.affinity | object | `{}` |  |
| gerrit.annotations | object | `{}` |  |
| gerrit.caCerts.enabled | bool | `false` | Flag for enabling additional CA certificates |
| gerrit.caCerts.image | string | `"eclipse-temurin:21.0.13.1_2-jre-alpine-3.24"` | Change init CA certificates container image |
| gerrit.caCerts.secret | string | `"secret-name"` | Name of the secret containing additional CA certificates |
| gerrit.deploy | bool | `true` | Flag to enable/disable Gerrit deploy. With `false` the operator makes no Gerrit account `admin`: only the Gerrit pod of this chart makes it. Another Gerrit must have this account, with the password of the Secret `<name>-admin-password`. Before you delete the namespace or the release, delete the Gerrit resource: see [Uninstallation](https://github.com/epam/edp-gerrit-operator#uninstallation) |
| gerrit.extraEnv | list | `[]` | Additional environment variables |
| gerrit.image | string | `"epamedp/edp-gerrit"` | Define gerrit docker image name. The entry point of another image must run `/docker-entrypoint-init.d/*.sh` before the start of Gerrit, with `su-exec` and the variables `GERRIT_USER` and `GERRIT_SITE`: see [edp-gerrit](https://github.com/epam/edp-gerrit) |
| gerrit.imagePullPolicy | string | `"IfNotPresent"` | If defined, a imagePullPolicy applied for gerrit deployment |
| gerrit.imagePullSecrets | string | `nil` | Secrets to pull from private Docker registry; |
| gerrit.ingress.annotations | object | `{"nginx.ingress.kubernetes.io/proxy-body-size":"0"}` | Annotations of the Ingress or OpenShift Route. proxy-body-size "0": no body limit. The ingress-nginx default (1m) rejects larger Git pushes with 413. To keep a limit, set a size, for example "512m" |
| gerrit.ingress.ingressClassName | string | `""` | IngressClass name, for example "nginx". Empty: the field is not set |
| gerrit.ingress.pathType | string | `"Prefix"` | pathType of the Ingress path: Prefix, Exact or ImplementationSpecific |
| gerrit.ingress.tls | list | `[]` | TLS of the Ingress. Helm template expressions in it are evaluated |
| gerrit.javaOptions | string | `""` | Values to add to JAVA_OPTIONS |
| gerrit.name | string | `"gerrit"` | Gerrit name. The operator makes the password Secret of the account `admin`, `<name>-admin-password`, and the Secret with the Gerrit hash of this password, `<name>-admin-token`. The Gerrit pod waits for the second one, and uses it only when it makes the account. To set the first password, make `<name>-admin-password` with the key `password` before the installation: at most 71 bytes, no line end. After a change of the password, delete `<name>-admin-token`: the operator makes it again, and a new data volume gets the new password. The operator makes the password Secret of the CI user, `<name>-ciuser-password`, and the GitServer Secret, `ci-gerrit`. A change of the password Secret does not change the token in the GitServer Secret or the password in Gerrit. A deleted password Secret comes back with a new password that Gerrit does not accept: write the old password into it |
| gerrit.nodeSelector | object | `{}` |  |
| gerrit.resources.limits.memory | string | `"2Gi"` |  |
| gerrit.resources.requests.cpu | string | `"100m"` |  |
| gerrit.resources.requests.memory | string | `"512Mi"` |  |
| gerrit.sso.enabled | bool | `true` |  |
| gerrit.sso.keycloakUrl | string | `"https://keycloak.example.com/auth"` | Keycloak URL. |
| gerrit.sso.kind | string | `"KeycloakRealm"` |  |
| gerrit.sso.name | string | `"main"` |  |
| gerrit.sso.quickLink.enabled | bool | `true` |  |
| gerrit.storage.size | string | `"1Gi"` | Size for Gerrit data volume |
| gerrit.tolerations | list | `[]` |  |
| gerrit.version | string | `"3.14.6"` | Define gerrit docker image tag. Lowest supported version: 3.14 |
| global.admins | list | `["stub_user_one@example.com"]` | Administrators of your tenant |
| global.developers | list | `["stub_user_one@example.com","stub_user_two@example.com"]` | Developers of your tenant |
| global.dnsWildCard | string | `nil` | a cluster DNS wildcard name |
| global.openshift.deploymentType | string | `"deployments"` | Which type of kind will be deployed to Openshift (values: deployments/deploymentConfigs) |
| global.platform | string | `"openshift"` | platform type that can be "kubernetes" or "openshift" |
| groupMemberSyncInterval | string | `"30m"` | If not defined the exponential formula with the max value of 1hr will be used |
| image.repository | string | `"epamedp/gerrit-operator"` | KubeRocketCI gerrit-operator Docker image name. The released image can be found on [Dockerhub](https://hub.docker.com/r/epamedp/gerrit-operator) |
| image.tag | string | `nil` | KubeRocketCI gerrit-operator Docker image tag. The released image can be found on [Dockerhub](https://hub.docker.com/r/epamedp/gerrit-operator/tags) |
| imagePullPolicy | string | `"IfNotPresent"` |  |
| imagePullSecrets | list | `[]` | Optional array of imagePullSecrets containing private registry credentials # Ref: https://kubernetes.io/docs/tasks/configure-pod-container/pull-image-private-registry |
| name | string | `"gerrit-operator"` | component name |
| nodeSelector | object | `{}` |  |
| podSecurityContext | object | `{"runAsNonRoot":true}` | Pod Security Context Ref: https://kubernetes.io/docs/tasks/configure-pod-container/security-context/ |
| projectSyncInterval | string | `"1h"` | Format: golang time.Duration-formatted string |
| resources.limits.memory | string | `"192Mi"` |  |
| resources.requests.cpu | string | `"50m"` |  |
| resources.requests.memory | string | `"64Mi"` |  |
| securityContext | object | `{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"readOnlyRootFilesystem":true}` | Container Security Context Ref: https://kubernetes.io/docs/tasks/configure-pod-container/security-context/ |
| tolerations | list | `[]` |  |

