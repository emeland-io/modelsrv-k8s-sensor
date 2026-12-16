package apiresources_test

import (
	"errors"
	"testing"

	"github.com/go-logr/logr"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.emeland.io/modelsrv/pkg/events"
	"go.emeland.io/modelsrv/pkg/model"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"

	"gitlab.com/emeland/k8s-model/internal/apiresources"
)

func rl(gv string, res ...metav1.APIResource) *metav1.APIResourceList {
	return &metav1.APIResourceList{GroupVersion: gv, APIResources: res}
}

func res(name, kind string, namespaced bool) metav1.APIResource {
	return metav1.APIResource{Name: name, Kind: kind, Namespaced: namespaced}
}

func newModel(t *testing.T) model.Model {
	t.Helper()
	m, err := model.NewModel(events.NewDummySink())
	require.NoError(t, err)
	return m
}

func findingKeys(t *testing.T, m model.Model) map[uuid.UUID]bool {
	t.Helper()
	fs, err := m.GetFindings()
	require.NoError(t, err)
	out := map[uuid.UUID]bool{}
	for _, f := range fs {
		out[f.GetFindingId()] = true
	}
	return out
}

var (
	ctxID  = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	nodeID = uuid.MustParse("22222222-2222-2222-2222-222222222222")
)

func TestClassify(t *testing.T) {
	tbl := apiresources.NewDefaultTable()
	require.NoError(t, tbl.Set("foo.io/*/widgets=ignored", apiresources.SourceCLI))
	require.NoError(t, tbl.Set("foo.io/v2/widgets=reported", apiresources.SourceCLI))

	got := apiresources.Classify(tbl, []*metav1.APIResourceList{
		rl("apps/v1", res("deployments", "Deployment", true), res("deployments/scale", "Scale", true)),
		rl("v1", res("configmaps", "ConfigMap", true)),
		rl("foo.io/v1", res("widgets", "Widget", true), res("gadgets", "Gadget", false), res("gadgets/status", "Gadget", false)),
		rl("foo.io/v2", res("widgets", "Widget", true)),
		nil,
	})

	assert.Equal(t, []apiresources.Resource{
		{Key: apiresources.Key{Group: "foo.io", Version: "v1", Resource: "gadgets"}, Kind: "Gadget", Namespaced: false},
		{Key: apiresources.Key{Group: "foo.io", Version: "v2", Resource: "widgets"}, Kind: "Widget", Namespaced: true},
	}, got)
}

func TestRegisterFindingType_Idempotent(t *testing.T) {
	m := newModel(t)
	require.NoError(t, apiresources.RegisterFindingType(m))
	require.NoError(t, apiresources.RegisterFindingType(m))
	ft := m.GetFindingTypeById(apiresources.FindingTypeID())
	require.NotNil(t, ft)
	assert.Equal(t, "Unknown K8s API resource", ft.GetDisplayName())
}

func TestReporter_NoFindingsUntilSubjectKnown(t *testing.T) {
	m := newModel(t)
	r := apiresources.NewReporter(logr.Discard(), m, apiresources.NewDefaultTable(), uuid.Nil)
	r.Apply([]*metav1.APIResourceList{rl("foo.io/v1", res("widgets", "Widget", true))}, nil)
	assert.Empty(t, findingKeys(t, m))

	r.ReportWithContext(ctxID)

	fs, err := m.GetFindings()
	require.NoError(t, err)
	require.Len(t, fs, 1)
	f := fs[0]
	k := apiresources.Key{Group: "foo.io", Version: "v1", Resource: "widgets"}
	assert.Equal(t, apiresources.FindingID(k), f.GetFindingId())
	assert.Equal(t, "Unknown K8s API resource: foo.io/v1/widgets", f.GetDisplayName())
	assert.Contains(t, f.GetDescription(), "Widget")
	assert.Contains(t, f.GetDescription(), "namespaced")
	assert.Contains(t, f.GetDescription(), "--set-api-resource foo.io/v1/widgets=ignored")
	require.Len(t, f.GetResources(), 1)
	assert.Equal(t, ctxID, f.GetResources()[0].ResourceId)
	assert.Equal(t, events.ContextResource, f.GetResources()[0].ResourceType)
	assert.NotNil(t, m.GetFindingTypeById(apiresources.FindingTypeID()))
}

func TestReporter_RescanAddsAndDeletes(t *testing.T) {
	m := newModel(t)
	r := apiresources.NewReporter(logr.Discard(), m, apiresources.NewDefaultTable(), uuid.Nil)
	r.ReportWithContext(ctxID)

	widgets := apiresources.FindingID(apiresources.Key{Group: "foo.io", Version: "v1", Resource: "widgets"})
	gadgets := apiresources.FindingID(apiresources.Key{Group: "bar.io", Version: "v1", Resource: "gadgets"})

	r.Apply([]*metav1.APIResourceList{rl("foo.io/v1", res("widgets", "Widget", true))}, nil)
	assert.Equal(t, map[uuid.UUID]bool{widgets: true}, findingKeys(t, m))

	r.Apply([]*metav1.APIResourceList{rl("bar.io/v1", res("gadgets", "Gadget", false))}, nil)
	assert.Equal(t, map[uuid.UUID]bool{gadgets: true}, findingKeys(t, m))

	// Re-applying the same result upserts instead of duplicating.
	r.Apply([]*metav1.APIResourceList{rl("bar.io/v1", res("gadgets", "Gadget", false))}, nil)
	assert.Len(t, findingKeys(t, m), 1)
}

func TestReporter_PartialFailureKeepsUnreachableGroups(t *testing.T) {
	m := newModel(t)
	r := apiresources.NewReporter(logr.Discard(), m, apiresources.NewDefaultTable(), uuid.Nil)
	r.ReportWithContext(ctxID)
	r.Apply([]*metav1.APIResourceList{
		rl("foo.io/v1", res("widgets", "Widget", true)),
		rl("bar.io/v1", res("gadgets", "Gadget", false)),
	}, nil)

	partial := &discovery.ErrGroupDiscoveryFailed{Groups: map[schema.GroupVersion]error{
		{Group: "foo.io", Version: "v1"}: errors.New("service unavailable"),
	}}
	r.Apply([]*metav1.APIResourceList{rl("apps/v1", res("deployments", "Deployment", true))}, partial)

	widgets := apiresources.FindingID(apiresources.Key{Group: "foo.io", Version: "v1", Resource: "widgets"})
	assert.Equal(t, map[uuid.UUID]bool{widgets: true}, findingKeys(t, m), "foo.io kept (unreachable), bar.io deleted (reachable, gone)")

	// The group recovers but no longer serves widgets: now it is deleted.
	r.Apply([]*metav1.APIResourceList{rl("foo.io/v1")}, nil)
	assert.Empty(t, findingKeys(t, m))
}

func TestReporter_UnknownErrorWithPartialListsKeepsEverything(t *testing.T) {
	m := newModel(t)
	r := apiresources.NewReporter(logr.Discard(), m, apiresources.NewDefaultTable(), uuid.Nil)
	r.ReportWithContext(ctxID)
	r.Apply([]*metav1.APIResourceList{rl("foo.io/v1", res("widgets", "Widget", true))}, nil)

	r.Apply([]*metav1.APIResourceList{rl("bar.io/v1", res("gadgets", "Gadget", false))}, errors.New("timeout"))
	assert.Len(t, findingKeys(t, m), 2, "existing finding kept, new one added")
}

func TestReporter_TotalFailureChangesNothing(t *testing.T) {
	m := newModel(t)
	r := apiresources.NewReporter(logr.Discard(), m, apiresources.NewDefaultTable(), uuid.Nil)
	r.ReportWithContext(ctxID)
	r.Apply([]*metav1.APIResourceList{rl("foo.io/v1", res("widgets", "Widget", true))}, nil)

	r.Apply(nil, errors.New("connection refused"))
	assert.Len(t, findingKeys(t, m), 1)
}

func TestReporter_FallbackLifecycle(t *testing.T) {
	m := newModel(t)
	r := apiresources.NewReporter(logr.Discard(), m, apiresources.NewDefaultTable(), nodeID)
	r.Apply([]*metav1.APIResourceList{rl("foo.io/v1", res("widgets", "Widget", true))}, nil)

	subjectOf := func() uuid.UUID {
		fs, err := m.GetFindings()
		require.NoError(t, err)
		require.Len(t, fs, 1)
		return fs[0].GetResources()[0].ResourceId
	}

	r.ReportFallback()
	assert.Equal(t, nodeID, subjectOf())

	r.ReportWithContext(ctxID)
	assert.Equal(t, ctxID, subjectOf())

	r.ReportFallback() // no-op while attached to the Context
	assert.Equal(t, ctxID, subjectOf())

	r.ClearContext()
	assert.Equal(t, nodeID, subjectOf())
}

func TestReporter_DeletesStaleFindingWithoutSubject(t *testing.T) {
	m := newModel(t)
	r := apiresources.NewReporter(logr.Discard(), m, apiresources.NewDefaultTable(), uuid.Nil)
	r.ReportWithContext(ctxID)
	r.Apply([]*metav1.APIResourceList{rl("foo.io/v1", res("widgets", "Widget", true))}, nil)
	r.ClearContext() // no fallback: subject becomes nil

	r.Apply([]*metav1.APIResourceList{rl("foo.io/v1")}, nil)
	assert.Empty(t, findingKeys(t, m))
}

func TestReporter_NilSafe(t *testing.T) {
	var r *apiresources.Reporter
	assert.NotPanics(t, func() {
		r.Apply(nil, nil)
		r.ReportWithContext(ctxID)
		r.ReportFallback()
		r.ClearContext()
	})
}
