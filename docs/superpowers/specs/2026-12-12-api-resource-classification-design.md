# API Resource Classification — Design

Status: agreed 2026-12-12

## Purpose

Report Kubernetes API resources that are served in the cluster but are neither
mapped to the EmELand model nor deliberately ignored by the sensor. The main
targets are third-party CRDs, which show up as landscape drift. Built-in
Kubernetes resources that the sensor does not map are ignored by default.

## Classification table

Each entry has a key and a label.

- **Key:** `group/version/resource`, the same order as `--crd-checklist` and as
  discovery's `GroupVersion`. The core group is written `v1/pods`, and
  `core/v1/pods` is accepted as an alias for the same key.
- **Wildcards:** a whole-segment `*` is allowed for version and resource, never
  for the group. Partial wildcards such as `v1*` are invalid. When several
  entries match, the most specific wins, in this order:
  1. exact (`g/v/r`)
  2. version wildcard (`g/*/r`)
  3. resource wildcard (`g/v/*`)
  4. both wildcards (`g/*/*`)
- **Labels:**
  - `known`: mapped to the EmELand model.
  - `ignored`: no finding.
  - `reported`: emits a finding.

  A discovered resource that matches no entry is treated as `reported`.
- **Static defaults:**
  - Exact `known` entries for every resource type a sensor controller maps.
  - `ignored` group wildcards (`<group>/*/*`, and `v1/*` for core) for every
    built-in group of Kubernetes 1.31, plus `metrics.k8s.io`.
  - A unit test fails when a mapped controller type has no `known` entry, or
    when a `known` entry has no mapped controller type.

## Configuration and precedence

Settings are applied in this order; the later step wins.

1. The static table.
2. Each `--set-api-resource <key>=<label>` (repeatable), in order. The last one
   wins on duplicates.
3. The env var `API_RESOURCE_OVERRIDES="<key>=<label>,<key>=<label>"`, in order.
   The last one wins on duplicates. The env var has the highest precedence.

Rules:

- The CLI and the env var may set `ignored` and `reported` on any key. They may
  set `known` only on a key that is statically `known`; anything else is a
  startup error.
- An invalid key, an invalid label or a missing `=` makes the sensor log the
  error and exit non-zero before it contacts the cluster.

## Discovery and findings

- **Package:** `internal/apiresources`. The startup discovery fetch
  (`ServerGroupsAndResources`) is made once and shared with `crdcheck`.
  `crdcheck` stays startup-only and otherwise unchanged.
- **What is checked:** every served version of every resource. Discovery names
  that contain `/` are subresources and are skipped.
- **Re-scan:**
  - `--api-resource-scan-interval` (default `10m`) sets the re-scan period. `0`
    means scan only at startup, and a negative value is a startup error.
  - `--api-resource-check` (env `FEATURE_API_RESOURCE_CHECK`, default `true`)
    turns the whole check on or off.
- **Reconciliation on each scan:**
  - Findings are upserted for `reported` resources and deleted for resources
    that are gone.
  - Groups that discovery could not reach (`ErrGroupDiscoveryFailed`) keep
    their existing findings.
  - A total discovery failure changes nothing and is logged.
- **FindingType:** kind `UnknownK8sAPIResource`, display name
  "Unknown K8s API resource". It is registered at startup in
  `mustRegisterFindingTypes`.
- **Findings:** one per key.
  - **ID:** `uuid.NewSHA1(typeID, key)`, so a re-scan updates the finding
    instead of duplicating it.
  - **Subject:** attached to the cluster Context (kube-system). It falls back
    to the sensor Node, using the same lifecycle as the `CRDNotAvailable`
    findings.
  - **Display name:** `Unknown K8s API resource: <key>`.
  - **Description:** the Kind, whether the resource is namespaced, and the hint
    `ignore via --set-api-resource <key>=ignored`.

## Listing

- `--list-api-resources` prints the table after all configuration is applied.
  It does not contact the cluster, and it exits 0.
- `--api-resources-output=table|yaml` selects the format; the default is
  `table`. Setting it without `--list-api-resources` is a startup error.
  - **`table`:** columns `GROUP VERSION RESOURCE LABEL SOURCE`, sorted by key.
    The core group is shown as `core`. SOURCE is the source that won: `static`,
    `cli` or `env`.
  - **`yaml`:** a list of entries with `key`, `group`, `version`, `resource`,
    `label`, `source`, and `overrides`, the full chain of `{source, label}`
    steps.

## Helm

- A `manager.apiResources` map (`key: label`) is rendered as repeated
  `--set-api-resource` args. This leaves the env var free for ad-hoc overrides
  with the highest precedence.
- `manager.apiResourceCheck` (bool) and `manager.apiResourceScanInterval`
  (duration string) map to the flags of the same name.
- The chart README documents the new values.
