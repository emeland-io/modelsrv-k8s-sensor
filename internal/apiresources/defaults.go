package apiresources

// DefaultEntries is the built-in classification table.
//
// Every "known" entry must correspond to a resource type that a controller
// in cmd/main.go maps; cmd/mapped_resources_test.go enforces this in both
// directions. The "ignored" entries cover every built-in group of
// Kubernetes 1.31 plus metrics.k8s.io, so only resources added to the
// cluster by third parties are reported.
var DefaultEntries = []StaticEntry{
	// EmELand CRDs
	{Key: "structure.emeland.io/v1alpha1/systems", Label: Known},
	{Key: "structure.emeland.io/v1alpha1/apis", Label: Known},
	{Key: "structure.emeland.io/v1alpha1/components", Label: Known},
	{Key: "structure.emeland.io/v1alpha1/systeminstances", Label: Known},
	{Key: "structure.emeland.io/v1alpha1/findingrules", Label: Known},

	// Workloads
	{Key: "apps/v1/deployments", Label: Known},
	{Key: "apps/v1/statefulsets", Label: Known},
	{Key: "apps/v1/daemonsets", Label: Known},
	{Key: "batch/v1/cronjobs", Label: Known},
	{Key: "batch/v1/jobs", Label: Known},

	// Core: namespaces (Contexts), services (APIInstances),
	// secrets (Helm releases), pods (image scan)
	{Key: "v1/namespaces", Label: Known},
	{Key: "v1/services", Label: Known},
	{Key: "v1/secrets", Label: Known},
	{Key: "v1/pods", Label: Known},

	{Key: "networking.k8s.io/v1/ingresses", Label: Known},

	// RBAC
	{Key: "rbac.authorization.k8s.io/v1/roles", Label: Known},
	{Key: "rbac.authorization.k8s.io/v1/clusterroles", Label: Known},
	{Key: "rbac.authorization.k8s.io/v1/rolebindings", Label: Known},
	{Key: "rbac.authorization.k8s.io/v1/clusterrolebindings", Label: Known},

	// Built-in Kubernetes 1.31 groups not otherwise mapped
	{Key: "v1/*", Label: Ignored},
	{Key: "admissionregistration.k8s.io/*/*", Label: Ignored},
	{Key: "apiextensions.k8s.io/*/*", Label: Ignored},
	{Key: "apiregistration.k8s.io/*/*", Label: Ignored},
	{Key: "apps/*/*", Label: Ignored},
	{Key: "authentication.k8s.io/*/*", Label: Ignored},
	{Key: "authorization.k8s.io/*/*", Label: Ignored},
	{Key: "autoscaling/*/*", Label: Ignored},
	{Key: "batch/*/*", Label: Ignored},
	{Key: "certificates.k8s.io/*/*", Label: Ignored},
	{Key: "coordination.k8s.io/*/*", Label: Ignored},
	{Key: "discovery.k8s.io/*/*", Label: Ignored},
	{Key: "events.k8s.io/*/*", Label: Ignored},
	{Key: "flowcontrol.apiserver.k8s.io/*/*", Label: Ignored},
	{Key: "internal.apiserver.k8s.io/*/*", Label: Ignored},
	{Key: "networking.k8s.io/*/*", Label: Ignored},
	{Key: "node.k8s.io/*/*", Label: Ignored},
	{Key: "policy/*/*", Label: Ignored},
	{Key: "rbac.authorization.k8s.io/*/*", Label: Ignored},
	{Key: "resource.k8s.io/*/*", Label: Ignored},
	{Key: "scheduling.k8s.io/*/*", Label: Ignored},
	{Key: "storage.k8s.io/*/*", Label: Ignored},
	{Key: "storagemigration.k8s.io/*/*", Label: Ignored},

	// Common aggregated API (metrics-server)
	{Key: "metrics.k8s.io/*/*", Label: Ignored},
}
