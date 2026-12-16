package apiresources

import (
	"context"
	"time"

	"k8s.io/client-go/discovery"
)

// Scanner re-runs discovery every Interval and feeds the result to Reporter.
// It implements manager.Runnable. With Interval <= 0 Start returns at once
// (startup-only scanning; the startup scan is done by the caller).
type Scanner struct {
	Reporter  *Reporter
	Discovery discovery.DiscoveryInterface
	Interval  time.Duration
}

// ScanOnce runs discovery once and applies the result.
func (s *Scanner) ScanOnce() {
	_, lists, err := s.Discovery.ServerGroupsAndResources()
	s.Reporter.Apply(lists, err)
}

// Start runs periodic scans until ctx is done.
func (s *Scanner) Start(ctx context.Context) error {
	if s.Interval <= 0 {
		return nil
	}
	ticker := time.NewTicker(s.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			s.ScanOnce()
		}
	}
}
