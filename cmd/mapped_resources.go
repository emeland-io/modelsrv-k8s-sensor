package main

import (
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	structurev1alpha1 "gitlab.com/emeland/k8s-model/api/k8s/v1alpha1"
	"gitlab.com/emeland/k8s-model/internal/controller"
)

// Every resource type a controller maps must appear in mappedObjects() and be
// labeled known in apiresources.DefaultEntries; mapped_resources_test.go
// enforces both directions.

type workloadSpec struct {
	kind         string
	resourceType string
	prototype    client.Object
	skipFunc     func(client.Object) bool
}

var workloadControllers = []workloadSpec{
	{"Deployment", "apps/deployments", &appsv1.Deployment{}, nil},
	{"StatefulSet", "apps/statefulsets", &appsv1.StatefulSet{}, nil},
	{"DaemonSet", "apps/daemonsets", &appsv1.DaemonSet{}, nil},
	{"CronJob", "batch/cronjobs", &batchv1.CronJob{}, nil},
	{"Job", "batch/jobs", &batchv1.Job{}, controller.IsOwnedByCronJob},
}

type apiInstanceSpec struct {
	kind         string
	resourceType string
	prototype    client.Object
}

var apiInstanceControllers = []apiInstanceSpec{
	{"Service", "/services", &corev1.Service{}},
	{"Ingress", "networking.k8s.io/ingresses", &networkingv1.Ingress{}},
}

type rbacSpec struct {
	kind      string
	prototype client.Object
}

var rbacBindingControllers = []rbacSpec{
	{"RoleBinding", &rbacv1.RoleBinding{}},
	{"ClusterRoleBinding", &rbacv1.ClusterRoleBinding{}},
}

var rbacRoleControllers = []rbacSpec{
	{"Role", &rbacv1.Role{}},
	{"ClusterRole", &rbacv1.ClusterRole{}},
}

// otherMappedObjects lists types handled by controllers that main sets up
// individually: the EmELand CRDs, Namespaces (Contexts), Secrets (Helm
// releases) and Pods (image scan).
var otherMappedObjects = []client.Object{
	&structurev1alpha1.System{},
	&structurev1alpha1.API{},
	&structurev1alpha1.Component{},
	&structurev1alpha1.SystemInstance{},
	&structurev1alpha1.FindingRule{},
	&corev1.Namespace{},
	&corev1.Secret{},
	&corev1.Pod{},
}

// mappedObjects returns a prototype of every resource type the sensor maps.
func mappedObjects() []client.Object {
	var out []client.Object
	for _, w := range workloadControllers {
		out = append(out, w.prototype)
	}
	for _, a := range apiInstanceControllers {
		out = append(out, a.prototype)
	}
	for _, r := range rbacBindingControllers {
		out = append(out, r.prototype)
	}
	for _, r := range rbacRoleControllers {
		out = append(out, r.prototype)
	}
	return append(out, otherMappedObjects...)
}
