# k8s-model

Kubernetes sensor for the EmELand model. It watches EmELand CRDs and native cluster resources, feeds them into [modelsrv](https://github.com/emeland-io/modelsrv) `v0.9.3-rc3` as a library, and serves the modelsrv REST/OpenAPI API from the same process.

The operator embeds `go.emeland.io/modelsrv` (`backend.New()` + `endpoint.NewHandler`) rather than re-implementing the model store. K8s controllers convert cluster state into modelsrv domain types; the shared event pipeline (phase-0 findings, replication to subscribers) comes from the library.

## Release

Maintainers publish a release by pushing a semver git tag to `main`:

```bash
git tag v0.2.0
git push origin v0.2.0
```

CI then publishes:

- Operator image: `ghcr.io/emeland-io/modelsrv-k8s-sensor:0.2.0`
- CRD chart: `ghcr.io/emeland-io/charts/modelsrv-k8s-crd:0.2.0`
- Operator chart: `ghcr.io/emeland-io/charts/modelsrv-k8s-sensor:0.2.0`

Chart publish runs after the operator image workflow completes successfully.

### Install (sysadmin)

```bash
helm install modelsrv-k8s-crd oci://ghcr.io/emeland-io/charts/modelsrv-k8s-crd \
  --version 0.2.0 \
  --namespace emeland-system \
  --create-namespace

helm install modelsrv-k8s oci://ghcr.io/emeland-io/charts/modelsrv-k8s-sensor \
  --version 0.2.0 \
  --namespace emeland-system
```

See [charts/modelsrv-k8s-crd/README.md](charts/modelsrv-k8s-crd/README.md) and [charts/modelsrv-k8s-sensor/README.md](charts/modelsrv-k8s-sensor/README.md) for details.

## API

The sensor exposes the modelsrv REST API (default `:8080`, flag `--api-bind-address` / env `API_ADDR`):

- `GET /api/...` — read model resources
- `GET /swagger/` — Swagger UI
- `POST /api/events/register` — register downstream replication subscribers
- `GET /api/events/history`, `GET /api/events/subscribers` — event stream metadata

Inbound replication (`POST /api/events/push`) is **disabled by default** because cluster reconciliation is the source of truth. Use `--allow-inbound-push` to opt in.

Controller-runtime health probes remain on `:8081`; secure metrics on `:8443`.

## Helm Release Scanning

The sensor can watch Helm v3/v4 release Secrets (`helm.sh/release.v1`) and create a SystemInstance for each installed chart. Workloads and services deployed by a release are automatically correlated to the SystemInstance.

Enabled by default. Disable with `--helm-release-scanning=false` or env `FEATURE_HELM_RELEASE_SCANNING=false`.

## API Resource Check

The sensor reads all API resources the cluster serves and classifies each one by
`group/version/resource` (core resources: `v1/<resource>`):

- `known`: mapped to the EmELand model.
- `ignored`: no finding.
- `reported`: emits an "Unknown K8s API resource" finding on the cluster Context,
  or on the sensor Node if there is no cluster Context.

A resource that matches no table entry counts as `reported`. The built-in table marks
every resource the sensor maps as `known` and all built-in Kubernetes groups as `ignored`.
Version and resource may be the wildcard `*`; the most specific entry wins
(`g/v/r` > `g/*/r` > `g/v/*` > `g/*/*`).

Overrides are applied in order, and the last one wins:

1. `--set-api-resource <key>=<label>` (repeatable)
2. `API_RESOURCE_OVERRIDES="<key>=<label>,<key>=<label>"` (highest precedence)

`known` can only be set on resources that the sensor maps.

```sh
manager --set-api-resource 'cert-manager.io/*/*=ignored' --list-api-resources
manager --list-api-resources --api-resources-output=yaml   # includes the override chain
```

`--list-api-resources` prints the effective table without contacting the cluster
and exits. Discovery re-runs every `--api-resource-scan-interval` (default `10m`,
`0` = startup only); `--api-resource-check=false` (or
`FEATURE_API_RESOURCE_CHECK=false`) disables the check.

## Authors

* [cypherfox](https://gitlab.com/cypherfox)

## License

This project is licensed under the Apache License 2.0.

You can find a copy of the license in the file [LICENSE](LICENSE)
