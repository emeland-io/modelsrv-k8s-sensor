// Package apiresources classifies the API resources served by the cluster
// as known (mapped to the EmELand model), ignored, or reported, and emits
// findings for the reported ones.
package apiresources

import (
	"fmt"
	"strings"
)

// Wildcard matches any version or any resource in a Key.
const Wildcard = "*"

// Key identifies an API resource as group/version/resource. Group is empty
// for the core group.
type Key struct {
	Group    string
	Version  string
	Resource string
}

// String returns "group/version/resource", or "version/resource" for the core group.
func (k Key) String() string {
	if k.Group == "" {
		return k.Version + "/" + k.Resource
	}
	return k.Group + "/" + k.Version + "/" + k.Resource
}

// GroupVersion returns the discovery GroupVersion string, e.g. "apps/v1" or "v1".
func (k Key) GroupVersion() string {
	if k.Group == "" {
		return k.Version
	}
	return k.Group + "/" + k.Version
}

// ParseKey parses "group/version/resource", "version/resource" (core group)
// or "core/version/resource". Version and resource may be the whole-segment
// wildcard "*"; the group may not.
func ParseKey(raw string) (Key, error) {
	parts := strings.Split(raw, "/")
	var k Key
	switch len(parts) {
	case 2:
		k = Key{Version: parts[0], Resource: parts[1]}
	case 3:
		if parts[0] == "" {
			return Key{}, fmt.Errorf("invalid key %q: empty group; write core resources as v1/pods or core/v1/pods", raw)
		}
		k = Key{Group: parts[0], Version: parts[1], Resource: parts[2]}
		if k.Group == "core" {
			k.Group = ""
		}
	default:
		return Key{}, fmt.Errorf("invalid key %q: expected group/version/resource", raw)
	}
	if k.Version == "" || k.Resource == "" {
		return Key{}, fmt.Errorf("invalid key %q: version and resource must not be empty", raw)
	}
	if strings.Contains(k.Group, Wildcard) {
		return Key{}, fmt.Errorf("invalid key %q: wildcards are not allowed in the group", raw)
	}
	for _, seg := range []string{k.Version, k.Resource} {
		if seg != Wildcard && strings.Contains(seg, Wildcard) {
			return Key{}, fmt.Errorf("invalid key %q: a wildcard must be a whole segment", raw)
		}
	}
	return k, nil
}

// matches reports whether the pattern k matches the concrete key c.
func (k Key) matches(c Key) bool {
	return k.Group == c.Group &&
		(k.Version == Wildcard || k.Version == c.Version) &&
		(k.Resource == Wildcard || k.Resource == c.Resource)
}

// rank orders patterns by specificity; lower is more specific:
// exact (0) < g/*/r (1) < g/v/* (2) < g/*/* (3).
func (k Key) rank() int {
	r := 0
	if k.Version == Wildcard {
		r++
	}
	if k.Resource == Wildcard {
		r += 2
	}
	return r
}

// Label classifies an API resource.
type Label string

const (
	// Known resources are mapped to the EmELand model by the sensor.
	Known Label = "known"
	// Ignored resources are deliberately not reported.
	Ignored Label = "ignored"
	// Reported resources produce an UnknownK8sAPIResource finding.
	Reported Label = "reported"
)

// ParseLabel parses one of "known", "ignored", "reported".
func ParseLabel(raw string) (Label, error) {
	switch l := Label(raw); l {
	case Known, Ignored, Reported:
		return l, nil
	}
	return "", fmt.Errorf("invalid label %q: expected known, ignored or reported", raw)
}
