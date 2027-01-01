[![Build](https://github.com/epam/edp-gerrit-operator/actions/workflows/build.yaml/badge.svg)](https://github.com/epam/edp-gerrit-operator/actions/workflows/build.yaml)
[![codecov](https://codecov.io/gh/epam/edp-gerrit-operator/branch/master/graph/badge.svg?token=8JOEVZL3VL)](https://codecov.io/gh/epam/edp-gerrit-operator)
[![Go Report Card](https://goreportcard.com/badge/github.com/epam/edp-gerrit-operator/v2)](https://goreportcard.com/report/github.com/epam/edp-gerrit-operator/v2)
[![GitHub license](https://img.shields.io/github/license/epam/edp-gerrit-operator)](https://github.com/epam/edp-gerrit-operator/blob/master/LICENSE-2.0)

# Gerrit Operator

| :heavy_exclamation_mark: Please refer to [KubeRocketCI documentation](https://docs.kuberocketci.io/) to get the notion of the main concepts and guidelines. |
| --- |

Get acquainted with the Gerrit Operator and the installation process as well as the local development, and architecture scheme.

## Overview

Gerrit Operator is a KubeRocketCI operator that is responsible for installing and configuring Gerrit. Operator installation can be applied on OpenShift container orchestration platform.

_**NOTE:** Operator is platform-independent, that is why there is a unified instruction for deploying._

## Prerequisites

1. Linux machine or Windows Subsystem for Linux instance with [Helm 3](https://helm.sh/docs/intro/install/) installed;
2. Cluster admin access to the cluster;
3. KubeRocketCI project/namespace is deployed by following the [Install KubeRocketCI](https://docs.kuberocketci.io/docs/operator-guide/install-kuberocketci) instruction.
4. Make sure Git [`FSMonitor`](https://www.git-scm.com/docs/git-fsmonitor--daemon) feature is turned off. This is due to [limitations](https://github.com/go-git/go-git/issues/299) of `go-git`.

## Installation

In order to install the KubeRocketCI Gerrit Operator, follow the steps below:

1. To add the Helm EPAMEDP Charts for local client, run "helm repo add":
     ```bash
     helm repo add epamedp https://epam.github.io/edp-helm-charts/stable
     ```
2. Choose available Helm chart version:
     ```bash
     helm search repo epamedp/gerrit-operator -l
     NAME                     CHART VERSION   APP VERSION     DESCRIPTION
     epamedp/gerrit-operator  2.27.0          2.27.0          A Helm chart for KubeRocketCI Gerrit Operator
     ```

    _**NOTE:** It is highly recommended to use the latest released version._

3. Full chart parameters available in [deploy-templates/README.md](deploy-templates/README.md).

4. Install operator in the <edp-project> namespace with the helm command; find below the installation command example:
    ```bash
    helm install gerrit-operator epamedp/gerrit-operator --version <chart_version> --namespace <edp-project> --set name=gerrit-operator --set global.platform=<platform_type> --set global.dnsWildCard=<cluster_DNS_wildcard>
    ```
5. Check the <edp-project> namespace that should contain Deployment with your operator in a running status.

## Uninstallation

Delete the resources of Gerrit first, while the operator runs: it removes their finalizers. A namespace that is deleted before them can stay in the state `Terminating`.

_**NOTE:** Step 4 deletes the Gerrit server that the chart installed, with its data volume and all Git repositories. Make a backup before it._

1. Delete the `GerritMergeRequest` resources. The operator abandons their open changes in Gerrit:
    ```bash
    kubectl --namespace <edp-project> delete gerritmergerequests.v2.edp.epam.com --all
    ```
    In an operator version without the correction for this case, the command does not end for a `GerritMergeRequest` whose change or project is gone in Gerrit: stop the command and remove the finalizer of each resource that stays:
    ```bash
    kubectl --namespace <edp-project> patch gerritmergerequests.v2.edp.epam.com <name> --type merge --patch '{"metadata":{"finalizers":null}}'
    ```
2. Delete the `Gerrit` resource. Projects, access rights and group members stay in the Gerrit server:
    ```bash
    kubectl --namespace <edp-project> delete gerrits.v2.edp.epam.com --all
    ```
3. Wait until this command finds no resources. Delete each resource that stays. A `GerritGroupMember` whose delete failed before is tried again after `groupMemberSyncInterval`:
    ```bash
    kubectl --namespace <edp-project> get gerritprojects,gerritprojectaccesses,gerritgroupmembers
    ```
4. Delete the release. Stop here when the namespace has other applications:
    ```bash
    helm uninstall gerrit-operator --namespace <edp-project>
    ```
    Then delete the namespace when it has only this install. This deletes all objects in it:
    ```bash
    kubectl delete namespace <edp-project>
    ```

## Local Development

In order to develop the operator, first set up a local environment. For details, please refer to the [Developer Guide](https://docs.kuberocketci.io/docs/developer-guide/local-development) page.

Development versions are also available, please refer to the [snapshot Helm Chart repository](https://epam.github.io/edp-helm-charts/snapshot/) page.

### Related Articles

- [Architecture Scheme of Gerrit Operator](documentation/arch.md)
- [Install KubeRocketCI](https://docs.kuberocketci.io/docs/operator-guide/install-kuberocketci)
