package apiresources

import (
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/go-logr/logr"
	"github.com/google/uuid"
	"go.emeland.io/modelsrv/pkg/events"
	"go.emeland.io/modelsrv/pkg/model"
	"go.emeland.io/modelsrv/pkg/model/common"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
)

// Resource is a served API resource classified as reported.
type Resource struct {
	Key        Key
	Kind       string
	Namespaced bool
}

// Classify returns the reported resources in lists, sorted by key.
// Subresources (names containing "/") are skipped.
func Classify(t *Table, lists []*metav1.APIResourceList) []Resource {
	var out []Resource
	for _, rl := range lists {
		if rl == nil {
			continue
		}
		gv, err := schema.ParseGroupVersion(rl.GroupVersion)
		if err != nil {
			continue
		}
		for _, r := range rl.APIResources {
			if strings.Contains(r.Name, "/") {
				continue
			}
			k := Key{Group: gv.Group, Version: gv.Version, Resource: r.Name}
			if label, _ := t.Lookup(k); label != Reported {
				continue
			}
			out = append(out, Resource{Key: k, Kind: r.Kind, Namespaced: r.Namespaced})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key.String() < out[j].Key.String() })
	return out
}

// Reporter keeps UnknownK8sAPIResource findings in line with discovery.
// Findings attach to the cluster Context, or to the sensor Node fallback
// while no Context is known. All methods are safe on a nil *Reporter.
type Reporter struct {
	log      logr.Logger
	model    model.Model
	table    *Table
	fallback *common.ResourceRef

	mu        sync.Mutex
	current   map[Key]Resource
	subject   *common.ResourceRef
	onContext bool
}

// NewReporter creates a Reporter. fallbackNodeID may be uuid.Nil (no fallback).
func NewReporter(log logr.Logger, m model.Model, t *Table, fallbackNodeID uuid.UUID) *Reporter {
	if log.GetSink() == nil {
		log = logr.Discard()
	}
	r := &Reporter{log: log.WithName("apiresources"), model: m, table: t, current: map[Key]Resource{}}
	if fallbackNodeID != uuid.Nil {
		r.fallback = &common.ResourceRef{ResourceId: fallbackNodeID, ResourceType: events.NodeResource}
	}
	return r
}

// Apply reconciles findings against one discovery result.
//   - lists == nil with an error: total failure, nothing changes.
//   - ErrGroupDiscoveryFailed: findings in the failed group-versions are kept.
//   - any other error with partial lists: no finding is deleted.
func (r *Reporter) Apply(lists []*metav1.APIResourceList, discoveryErr error) {
	if r == nil {
		return
	}
	if discoveryErr != nil && lists == nil {
		r.log.Error(discoveryErr, "API resource discovery failed; keeping existing findings")
		return
	}
	unreachable, keepAll := unreachableGroupVersions(discoveryErr)
	if discoveryErr != nil {
		r.log.Info("partial API resource discovery failure",
			"err", discoveryErr.Error(), "unreachableGroupVersions", len(unreachable), "keepAllExisting", keepAll)
	}

	next := map[Key]Resource{}
	for _, res := range Classify(r.table, lists) {
		next[res.Key] = res
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	for k, res := range r.current {
		if _, still := next[k]; still {
			continue
		}
		if keepAll || unreachable[k.GroupVersion()] {
			next[k] = res
			continue
		}
		r.deleteFinding(k)
	}
	r.current = next
	r.emitAllLocked()
	r.log.Info("API resource scan complete", "reported", len(next))
}

// ReportWithContext attaches findings to the cluster Context.
func (r *Reporter) ReportWithContext(clusterContextID uuid.UUID) {
	if r == nil || clusterContextID == uuid.Nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.subject = &common.ResourceRef{ResourceId: clusterContextID, ResourceType: events.ContextResource}
	r.onContext = true
	r.emitAllLocked()
}

// ReportFallback attaches findings to the sensor Node unless they are
// already attached to the cluster Context.
func (r *Reporter) ReportFallback() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.onContext || r.fallback == nil {
		return
	}
	r.subject = r.fallback
	r.emitAllLocked()
}

// ClearContext detaches from the cluster Context and re-attaches to the
// sensor Node if one is configured.
func (r *Reporter) ClearContext() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.onContext = false
	r.subject = nil
	r.mu.Unlock()
	r.ReportFallback()
}

func (r *Reporter) emitAllLocked() {
	if r.subject == nil || len(r.current) == 0 {
		return
	}
	if err := RegisterFindingType(r.model); err != nil {
		r.log.Error(err, "unable to register UnknownK8sAPIResource finding type")
		return
	}
	for _, res := range r.current {
		if err := r.model.AddFinding(newFinding(res, *r.subject)); err != nil {
			r.log.Error(err, "unable to upsert UnknownK8sAPIResource finding", "key", res.Key.String())
		}
	}
}

func (r *Reporter) deleteFinding(k Key) {
	err := r.model.DeleteFindingById(FindingID(k))
	if err != nil && !errors.Is(err, common.ErrFindingNotFound) {
		r.log.Error(err, "unable to delete UnknownK8sAPIResource finding", "key", k.String())
	}
}

// unreachableGroupVersions returns the failed group-versions of an
// ErrGroupDiscoveryFailed. keepAll is true for any other non-nil error,
// because then it is unknown which groups were affected.
func unreachableGroupVersions(err error) (map[string]bool, bool) {
	out := map[string]bool{}
	if err == nil {
		return out, false
	}
	var gerr *discovery.ErrGroupDiscoveryFailed
	if !errors.As(err, &gerr) {
		return out, true
	}
	for gv := range gerr.Groups {
		out[gv.String()] = true
	}
	return out, false
}
