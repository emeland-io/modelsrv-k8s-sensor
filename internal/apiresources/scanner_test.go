package apiresources_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"

	"gitlab.com/emeland/k8s-model/internal/apiresources"
)

// stubDiscovery serves a mutable resource list; only ServerGroupsAndResources is used.
type stubDiscovery struct {
	discovery.DiscoveryInterface
	mu    sync.Mutex
	lists []*metav1.APIResourceList
}

func (s *stubDiscovery) set(lists ...*metav1.APIResourceList) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lists = lists
}

func (s *stubDiscovery) ServerGroupsAndResources() ([]*metav1.APIGroup, []*metav1.APIResourceList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil, s.lists, nil
}

func TestScanner_ScanOnce(t *testing.T) {
	m := newModel(t)
	r := apiresources.NewReporter(logr.Discard(), m, apiresources.NewDefaultTable(), uuid.Nil)
	r.ReportWithContext(ctxID)
	d := &stubDiscovery{}
	d.set(rl("foo.io/v1", res("widgets", "Widget", true)))

	(&apiresources.Scanner{Reporter: r, Discovery: d}).ScanOnce()
	assert.Len(t, findingKeys(t, m), 1)
}

func TestScanner_ZeroIntervalReturnsImmediately(t *testing.T) {
	s := &apiresources.Scanner{Interval: 0}
	done := make(chan error, 1)
	go func() { done <- s.Start(context.Background()) }()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("Start did not return for interval 0")
	}
}

func TestScanner_PeriodicRescanPicksUpChanges(t *testing.T) {
	m := newModel(t)
	r := apiresources.NewReporter(logr.Discard(), m, apiresources.NewDefaultTable(), uuid.Nil)
	r.ReportWithContext(ctxID)
	d := &stubDiscovery{}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- (&apiresources.Scanner{Reporter: r, Discovery: d, Interval: 10 * time.Millisecond}).Start(ctx)
	}()

	d.set(rl("foo.io/v1", res("widgets", "Widget", true)))
	assert.Eventually(t, func() bool { return len(findingKeys(t, m)) == 1 }, 2*time.Second, 10*time.Millisecond)

	cancel()
	assert.NoError(t, <-done)
}
