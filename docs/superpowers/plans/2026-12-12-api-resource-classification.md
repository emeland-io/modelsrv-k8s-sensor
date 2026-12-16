# API Resource Classification Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Classify every API resource the cluster serves as `known`, `ignored` or `reported`, using a table that can be overridden from the CLI and the environment, and emit an "Unknown K8s API resource" Finding for each `reported` resource.

**Architecture:** A new package `internal/apiresources` holds:
- the key and label types and the classification table (static defaults plus overrides);
- the listing output;
- a `Reporter` that turns discovery results into findings and reconciles them on each scan;
- a `Scanner` manager runnable that re-runs discovery periodically.

`cmd/main.go` builds the table right after flag parsing and handles `--list-api-resources` before it contacts the cluster. It shares one startup discovery fetch between `crdcheck` and the new reporter. The `NamespaceReconciler` now notifies a list of cluster-subject reporters instead of only the CRD reporter.

**Tech Stack:**
- Go 1.27
- controller-runtime v0.19
- client-go discovery v0.31
- go.emeland.io/modelsrv v0.16 (model and finding API)
- testify for package tests, Ginkgo/Gomega in `internal/controller`
- gopkg.in/yaml.v3
- Helm

**Spec:** `docs/superpowers/specs/2026-12-12-api-resource-classification-design.md`

## Global Constraints

- **Module path:** `gitlab.com/emeland/k8s-model`. The new package is `gitlab.com/emeland/k8s-model/internal/apiresources`.
- **Key format:** `group/version/resource`. The core group is written `v1/pods`, and `core/v1/pods` is an alias for it. Wildcards are whole-segment `*`, in version and resource only.
- **Specificity order:** exact, then `g/*/r`, then `g/v/*`, then `g/*/*`.
- **Labels:** exactly `known`, `ignored`, `reported`, lowercase. A key with no matching entry counts as `reported`.
- **Precedence:** static table, then each `--set-api-resource` in order, then `API_RESOURCE_OVERRIDES` (comma-separated) in order. The last one wins.
- **`known` from overrides:** allowed only on keys that are statically `known`.
- **Flags:**
  - `--set-api-resource` (repeatable)
  - `--list-api-resources`
  - `--api-resources-output=table|yaml` (default `table`, and only together with `--list-api-resources`)
  - `--api-resource-check` (env `FEATURE_API_RESOURCE_CHECK`, default `true`)
  - `--api-resource-scan-interval` (default `10m`; `0` means startup only; a negative value is an error)
- **Finding kind:** `UnknownK8sAPIResource`. The FindingType display name is `Unknown K8s API resource`, and each finding's display name is `Unknown K8s API resource: <key>`.
- **Invalid configuration:** log the error and exit non-zero before contacting the cluster. `--list-api-resources` exits 0 and never contacts the cluster.
- **Test commands:**
  - Run package tests with `go test ./internal/apiresources/... ./internal/crdcheck/... ./cmd/...`.
  - The `internal/controller` tests need envtest, so run them with `make test`.

## Review Focus

1. **Same resource spelled two ways** (`core/v1/configmaps` and `v1/configmaps`): both overrides must land on one entry, and the last one wins. This is pinned in Task 2.
2. **Sloppy `API_RESOURCE_OVERRIDES`** (spaces, empty segments, trailing comma, or empty string): tolerated, with no error and no empty override. This is pinned in Tasks 2 and 4.
3. **Discovery returns partial lists together with an error that is not `ErrGroupDiscoveryFailed`:** no existing finding may be deleted, because we can't tell what was unreachable. This is pinned in Task 6.
4. **A reported resource disappears while no subject is set** (the Context was cleared and there is no Node fallback): the stale finding must still be deleted. This is pinned in Task 6.
5. **One resource served in two versions, where an exact entry overrides a version wildcard:** each version is classified on its own, so only the reported version gets a finding. This is pinned in Task 6.

---

## File Structure

| File | Responsibility |
|---|---|
| `internal/apiresources/key.go` (create) | `Key`, `ParseKey`, wildcard matching and specificity rank; `Label`, `ParseLabel` |
| `internal/apiresources/table.go` (create) | `Table`, `Source`, `Step`, `Entry`, `StaticEntry`, `Set` / `SetAll` / `Lookup` / `Entries`, `ParseOverrideList` |
| `internal/apiresources/defaults.go` (create) | `DefaultEntries`: the static known and ignored entries |
| `internal/apiresources/list.go` (create) | `Format`, `ParseFormat`, `Write` (table and yaml) |
| `internal/apiresources/finding.go` (create) | FindingType registration, deterministic IDs, building findings |
| `internal/apiresources/reporter.go` (create) | `Resource`, `Classify`, `Reporter` (Apply, subject lifecycle) |
| `internal/apiresources/scanner.go` (create) | `Scanner`, a `manager.Runnable` for periodic re-scans |
| `internal/apiresources/*_test.go` (create) | unit tests |
| `internal/crdcheck/crdcheck.go` (modify) | split out `CheckResources` so the discovery result can be shared |
| `internal/controller/namespace_controller.go` (modify) | `ClusterSubjectReporter` interface and a `Reporters` slice |
| `cmd/apiresources.go` (create) | flag value type, table building, flag validation |
| `cmd/mapped_resources.go` (create) | the controller registration tables as package-level vars, plus `mappedObjects()` |
| `cmd/main.go` (modify) | flags, list-and-exit, shared discovery, wiring |
| `charts/modelsrv-k8s-sensor/{values.yaml,values.schema.json,templates/deployment.yaml,README.md}` (modify) | Helm values to args |
| `README.md` (modify) | feature docs |

---

### Task 1: Key and Label types

**Files:**
- Create: `internal/apiresources/key.go`
- Test: `internal/apiresources/key_test.go`

**Interfaces:**
- Produces:
  - `type Key struct{ Group, Version, Resource string }`
  - `func (Key) String() string`
  - `func (Key) GroupVersion() string`
  - `func ParseKey(string) (Key, error)`
  - `const Wildcard = "*"`
  - unexported `func (Key) matches(Key) bool` and `func (Key) rank() int`
  - `type Label string` with the constants `Known`, `Ignored`, `Reported`
  - `func ParseLabel(string) (Label, error)`

- [ ] **Step 1: Write the failing test**

```go
package apiresources_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/emeland/k8s-model/internal/apiresources"
)

func TestParseKey_Valid(t *testing.T) {
	cases := []struct {
		raw  string
		want apiresources.Key
		str  string
	}{
		{"apps/v1/deployments", apiresources.Key{Group: "apps", Version: "v1", Resource: "deployments"}, "apps/v1/deployments"},
		{"v1/pods", apiresources.Key{Version: "v1", Resource: "pods"}, "v1/pods"},
		{"core/v1/pods", apiresources.Key{Version: "v1", Resource: "pods"}, "v1/pods"},
		{"cert-manager.io/*/certificates", apiresources.Key{Group: "cert-manager.io", Version: "*", Resource: "certificates"}, "cert-manager.io/*/certificates"},
		{"apps/*/*", apiresources.Key{Group: "apps", Version: "*", Resource: "*"}, "apps/*/*"},
		{"v1/*", apiresources.Key{Version: "v1", Resource: "*"}, "v1/*"},
	}
	for _, c := range cases {
		t.Run(c.raw, func(t *testing.T) {
			got, err := apiresources.ParseKey(c.raw)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
			assert.Equal(t, c.str, got.String())
		})
	}
}

func TestParseKey_Invalid(t *testing.T) {
	for _, raw := range []string{
		"", "pods", "/v1/pods", "/pods", "apps//deployments", "apps/v1/",
		"a/b/c/d", "apps/v1/deployments/scale", "*/v1/pods", "ap*/v1/pods",
		"apps/v*/deployments", "apps/v1/deploy*",
	} {
		_, err := apiresources.ParseKey(raw)
		assert.Error(t, err, "expected error for %q", raw)
	}
}

func TestKey_GroupVersion(t *testing.T) {
	assert.Equal(t, "apps/v1", apiresources.Key{Group: "apps", Version: "v1", Resource: "x"}.GroupVersion())
	assert.Equal(t, "v1", apiresources.Key{Version: "v1", Resource: "pods"}.GroupVersion())
}

func TestParseLabel(t *testing.T) {
	for _, l := range []apiresources.Label{apiresources.Known, apiresources.Ignored, apiresources.Reported} {
		got, err := apiresources.ParseLabel(string(l))
		require.NoError(t, err)
		assert.Equal(t, l, got)
	}
	for _, raw := range []string{"", "Known", "IGNORED", "unknown"} {
		_, err := apiresources.ParseLabel(raw)
		assert.Error(t, err, raw)
	}
}
```

- [ ] **Step 2: Run the test and confirm it fails**

Run: `go test ./internal/apiresources/...`
Expected: FAIL. The build fails because package `apiresources` does not exist.

- [ ] **Step 3: Write the implementation**

```go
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
```

- [ ] **Step 4: Run the tests and confirm they pass**

Run: `go test ./internal/apiresources/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/apiresources/key.go internal/apiresources/key_test.go
git commit -m "feat(apiresources): add key and label parsing"
```

---

### Task 2: Classification table, defaults and overrides

**Files:**
- Create: `internal/apiresources/table.go`, `internal/apiresources/defaults.go`
- Test: `internal/apiresources/table_test.go`

**Interfaces:**
- Consumes: `Key`, `ParseKey`, `Label`, `ParseLabel`, `matches`, `rank` from Task 1.
- Produces:
  - `type Source string` with the constants `SourceStatic`, `SourceCLI`, `SourceEnv`, `SourceDefault`
  - `type Step struct{ Source Source; Label Label }`, with yaml tags `source` and `label`
  - `type Entry struct{ Key Key; Label Label; Source Source; Chain []Step }`
  - `type StaticEntry struct{ Key string; Label Label }`
  - `type Table`
  - `func NewTable([]StaticEntry) *Table`
  - `func NewDefaultTable() *Table`
  - `func (*Table) Set(raw string, src Source) error`
  - `func (*Table) SetAll(raws []string, src Source) error`
  - `func (*Table) Lookup(Key) (Label, Source)`
  - `func (*Table) Entries() []Entry`, sorted by `Key.String()`
  - `func ParseOverrideList(string) []string`
  - `var DefaultEntries []StaticEntry`

- [ ] **Step 1: Write the failing test**

```go
package apiresources_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/emeland/k8s-model/internal/apiresources"
)

func key(t *testing.T, raw string) apiresources.Key {
	t.Helper()
	k, err := apiresources.ParseKey(raw)
	require.NoError(t, err)
	return k
}

func TestDefaultTable_Lookup(t *testing.T) {
	tbl := apiresources.NewDefaultTable()
	cases := []struct {
		key    string
		label  apiresources.Label
		source apiresources.Source
	}{
		{"apps/v1/deployments", apiresources.Known, apiresources.SourceStatic},
		{"v1/pods", apiresources.Known, apiresources.SourceStatic},
		{"structure.emeland.io/v1alpha1/systems", apiresources.Known, apiresources.SourceStatic},
		{"apps/v1/replicasets", apiresources.Ignored, apiresources.SourceStatic},
		{"apps/v1beta1/deployments", apiresources.Ignored, apiresources.SourceStatic},
		{"v1/configmaps", apiresources.Ignored, apiresources.SourceStatic},
		{"metrics.k8s.io/v1beta1/pods", apiresources.Ignored, apiresources.SourceStatic},
		{"cert-manager.io/v1/certificates", apiresources.Reported, apiresources.SourceDefault},
		{"structure.emeland.io/v1alpha1/somethingnew", apiresources.Reported, apiresources.SourceDefault},
	}
	for _, c := range cases {
		label, source := tbl.Lookup(key(t, c.key))
		assert.Equal(t, c.label, label, c.key)
		assert.Equal(t, c.source, source, c.key)
	}
}

func TestLookup_Specificity(t *testing.T) {
	tbl := apiresources.NewTable([]apiresources.StaticEntry{
		{Key: "example.com/*/*", Label: apiresources.Ignored},
		{Key: "example.com/v1/*", Label: apiresources.Reported},
		{Key: "example.com/*/widgets", Label: apiresources.Ignored},
		{Key: "example.com/v1/gizmos", Label: apiresources.Known},
	})
	cases := map[string]apiresources.Label{
		"example.com/v1/gizmos":  apiresources.Known,    // exact
		"example.com/v1/widgets": apiresources.Ignored,  // g/*/r beats g/v/*
		"example.com/v1/gadgets": apiresources.Reported, // g/v/* beats g/*/*
		"example.com/v2/gadgets": apiresources.Ignored,  // g/*/*
		"other.com/v1/gadgets":   apiresources.Reported, // no match
	}
	for raw, want := range cases {
		got, _ := tbl.Lookup(key(t, raw))
		assert.Equal(t, want, got, raw)
	}
}

func TestSet_OverridesAndRecordsChain(t *testing.T) {
	tbl := apiresources.NewDefaultTable()
	require.NoError(t, tbl.Set("apps/v1/deployments=ignored", apiresources.SourceCLI))
	require.NoError(t, tbl.Set("apps/v1/deployments=known", apiresources.SourceEnv))

	label, source := tbl.Lookup(key(t, "apps/v1/deployments"))
	assert.Equal(t, apiresources.Known, label)
	assert.Equal(t, apiresources.SourceEnv, source)

	var found *apiresources.Entry
	for _, e := range tbl.Entries() {
		if e.Key.String() == "apps/v1/deployments" {
			e := e
			found = &e
		}
	}
	require.NotNil(t, found)
	assert.Equal(t, []apiresources.Step{
		{Source: apiresources.SourceStatic, Label: apiresources.Known},
		{Source: apiresources.SourceCLI, Label: apiresources.Ignored},
		{Source: apiresources.SourceEnv, Label: apiresources.Known},
	}, found.Chain)
}

func TestSet_NewWildcardEntry(t *testing.T) {
	tbl := apiresources.NewDefaultTable()
	require.NoError(t, tbl.Set("cert-manager.io/*/*=ignored", apiresources.SourceCLI))
	label, source := tbl.Lookup(key(t, "cert-manager.io/v1/certificates"))
	assert.Equal(t, apiresources.Ignored, label)
	assert.Equal(t, apiresources.SourceCLI, source)
}

func TestSet_CoreAliasHitsSameEntry(t *testing.T) {
	tbl := apiresources.NewDefaultTable()
	require.NoError(t, tbl.Set("core/v1/configmaps=reported", apiresources.SourceCLI))
	require.NoError(t, tbl.Set("v1/configmaps=ignored", apiresources.SourceCLI))

	label, _ := tbl.Lookup(key(t, "v1/configmaps"))
	assert.Equal(t, apiresources.Ignored, label)
	n := 0
	for _, e := range tbl.Entries() {
		if e.Key.String() == "v1/configmaps" {
			n++
			assert.Len(t, e.Chain, 2)
		}
	}
	assert.Equal(t, 1, n)
}

func TestSet_Invalid(t *testing.T) {
	for _, raw := range []string{
		"apps/v1/deployments",            // no '='
		"apps/v1/deployments=bogus",      // bad label
		"=ignored",                       // bad key
		"cert-manager.io/v1/issuers=known", // known on a non-static-known key
		"apps/*/*=known",                 // known on a wildcard
	} {
		tbl := apiresources.NewDefaultTable()
		assert.Error(t, tbl.Set(raw, apiresources.SourceCLI), raw)
	}
}

func TestSetAll_StopsAtFirstError(t *testing.T) {
	tbl := apiresources.NewDefaultTable()
	err := tbl.SetAll([]string{"foo.io/v1/a=ignored", "nonsense", "foo.io/v1/b=ignored"}, apiresources.SourceCLI)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nonsense")
}

func TestParseOverrideList(t *testing.T) {
	assert.Nil(t, apiresources.ParseOverrideList(""))
	assert.Nil(t, apiresources.ParseOverrideList(" , ,"))
	assert.Equal(t, []string{"a/v1/x=ignored", "b/v1/y=reported"},
		apiresources.ParseOverrideList(" a/v1/x=ignored , ,b/v1/y=reported,"))
}

func TestNewTable_PanicsOnDuplicate(t *testing.T) {
	assert.Panics(t, func() {
		apiresources.NewTable([]apiresources.StaticEntry{
			{Key: "v1/pods", Label: apiresources.Known},
			{Key: "core/v1/pods", Label: apiresources.Ignored},
		})
	})
}

func TestEntries_SortedAndCopied(t *testing.T) {
	tbl := apiresources.NewDefaultTable()
	entries := tbl.Entries()
	for i := 1; i < len(entries); i++ {
		assert.Less(t, entries[i-1].Key.String(), entries[i].Key.String())
	}
	entries[0].Chain[0].Label = apiresources.Reported
	assert.NotEqual(t, apiresources.Reported, tbl.Entries()[0].Chain[0].Label)
}
```

- [ ] **Step 2: Run the test and confirm it fails**

Run: `go test ./internal/apiresources/...`
Expected: FAIL. The build fails with `undefined: apiresources.NewDefaultTable`, among others.

- [ ] **Step 3: Write `table.go`**

```go
package apiresources

import (
	"fmt"
	"sort"
	"strings"
)

// Source records where a table entry's label came from.
type Source string

const (
	// SourceStatic is the built-in table.
	SourceStatic Source = "static"
	// SourceCLI is a --set-api-resource flag.
	SourceCLI Source = "cli"
	// SourceEnv is the API_RESOURCE_OVERRIDES environment variable.
	SourceEnv Source = "env"
	// SourceDefault is returned by Lookup when no entry matches.
	SourceDefault Source = "default"
)

// Step is one assignment of a label to an entry.
type Step struct {
	Source Source `yaml:"source"`
	Label  Label  `yaml:"label"`
}

// Entry is one row of the table.
type Entry struct {
	Key    Key
	Label  Label
	Source Source
	// Chain lists every assignment to this entry, oldest first.
	Chain []Step
}

// StaticEntry is one built-in row, written as a key string.
type StaticEntry struct {
	Key   string
	Label Label
}

// Table maps API resource keys (possibly with wildcards) to labels.
type Table struct {
	entries     map[Key]*Entry
	staticKnown map[Key]bool
}

// NewTable builds a table from static entries. It panics on an invalid or
// duplicate key, as these are programming errors in the built-in table.
func NewTable(static []StaticEntry) *Table {
	t := &Table{entries: map[Key]*Entry{}, staticKnown: map[Key]bool{}}
	for _, s := range static {
		k, err := ParseKey(s.Key)
		if err != nil {
			panic(fmt.Sprintf("static API resource table: %v", err))
		}
		if _, dup := t.entries[k]; dup {
			panic(fmt.Sprintf("static API resource table: duplicate key %q", k))
		}
		t.entries[k] = &Entry{
			Key:    k,
			Label:  s.Label,
			Source: SourceStatic,
			Chain:  []Step{{Source: SourceStatic, Label: s.Label}},
		}
		if s.Label == Known {
			t.staticKnown[k] = true
		}
	}
	return t
}

// NewDefaultTable builds a table from DefaultEntries.
func NewDefaultTable() *Table {
	return NewTable(DefaultEntries)
}

// Set applies one "<key>=<label>" override. Only keys that are statically
// known may be labeled known.
func (t *Table) Set(raw string, source Source) error {
	rawKey, rawLabel, ok := strings.Cut(raw, "=")
	if !ok {
		return fmt.Errorf("invalid override %q: expected <key>=<label>", raw)
	}
	k, err := ParseKey(strings.TrimSpace(rawKey))
	if err != nil {
		return fmt.Errorf("override %q: %w", raw, err)
	}
	l, err := ParseLabel(strings.TrimSpace(rawLabel))
	if err != nil {
		return fmt.Errorf("override %q: %w", raw, err)
	}
	if l == Known && !t.staticKnown[k] {
		return fmt.Errorf("override %q: only resources the sensor maps can be labeled known", raw)
	}
	e, exists := t.entries[k]
	if !exists {
		e = &Entry{Key: k}
		t.entries[k] = e
	}
	e.Label = l
	e.Source = source
	e.Chain = append(e.Chain, Step{Source: source, Label: l})
	return nil
}

// SetAll applies overrides in order and stops at the first error.
func (t *Table) SetAll(raws []string, source Source) error {
	for _, raw := range raws {
		if err := t.Set(raw, source); err != nil {
			return err
		}
	}
	return nil
}

// ParseOverrideList splits a comma-separated override list, trimming
// whitespace and dropping empty segments.
func ParseOverrideList(raw string) []string {
	var out []string
	for _, s := range strings.Split(raw, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Lookup classifies a concrete (wildcard-free) key using the most specific
// matching entry. Without a match it returns (Reported, SourceDefault).
func (t *Table) Lookup(k Key) (Label, Source) {
	var best *Entry
	for _, e := range t.entries {
		if !e.Key.matches(k) {
			continue
		}
		if best == nil || e.Key.rank() < best.Key.rank() {
			best = e
		}
	}
	if best == nil {
		return Reported, SourceDefault
	}
	return best.Label, best.Source
}

// Entries returns copies of all entries sorted by key string.
func (t *Table) Entries() []Entry {
	out := make([]Entry, 0, len(t.entries))
	for _, e := range t.entries {
		c := *e
		c.Chain = append([]Step(nil), e.Chain...)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key.String() < out[j].Key.String() })
	return out
}
```

- [ ] **Step 4: Write `defaults.go`**

```go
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
```

- [ ] **Step 5: Run the tests and confirm they pass**

Run: `go test ./internal/apiresources/...`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add internal/apiresources/table.go internal/apiresources/defaults.go internal/apiresources/table_test.go
git commit -m "feat(apiresources): add classification table with static defaults and overrides"
```

---

### Task 3: Table listing output

**Files:**
- Create: `internal/apiresources/list.go`
- Test: `internal/apiresources/list_test.go`

**Interfaces:**
- Consumes: `Table`, `Entries`, `Step` from Task 2.
- Produces:
  - `type Format string` with the constants `FormatTable = "table"` and `FormatYAML = "yaml"`
  - `func ParseFormat(string) (Format, error)`
  - `func Write(w io.Writer, t *Table, f Format) error`

- [ ] **Step 1: Write the failing test**

```go
package apiresources_test

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"gitlab.com/emeland/k8s-model/internal/apiresources"
)

func TestParseFormat(t *testing.T) {
	f, err := apiresources.ParseFormat("table")
	require.NoError(t, err)
	assert.Equal(t, apiresources.FormatTable, f)
	f, err = apiresources.ParseFormat("yaml")
	require.NoError(t, err)
	assert.Equal(t, apiresources.FormatYAML, f)
	_, err = apiresources.ParseFormat("json")
	assert.Error(t, err)
}

func TestWrite_Table(t *testing.T) {
	tbl := apiresources.NewDefaultTable()
	require.NoError(t, tbl.Set("cert-manager.io/*/*=ignored", apiresources.SourceCLI))

	var buf bytes.Buffer
	require.NoError(t, apiresources.Write(&buf, tbl, apiresources.FormatTable))
	out := buf.String()

	lines := strings.Split(strings.TrimSpace(out), "\n")
	assert.Regexp(t, `^GROUP\s+VERSION\s+RESOURCE\s+LABEL\s+SOURCE$`, lines[0])
	assert.Len(t, lines, len(tbl.Entries())+1)
	assert.Regexp(t, regexp.MustCompile(`(?m)^apps\s+v1\s+deployments\s+known\s+static$`), out)
	assert.Regexp(t, regexp.MustCompile(`(?m)^core\s+v1\s+pods\s+known\s+static$`), out)
	assert.Regexp(t, regexp.MustCompile(`(?m)^cert-manager\.io\s+\*\s+\*\s+ignored\s+cli$`), out)
}

func TestWrite_YAML(t *testing.T) {
	tbl := apiresources.NewDefaultTable()
	require.NoError(t, tbl.Set("apps/v1/deployments=ignored", apiresources.SourceCLI))

	var buf bytes.Buffer
	require.NoError(t, apiresources.Write(&buf, tbl, apiresources.FormatYAML))

	var got []struct {
		Key       string              `yaml:"key"`
		Group     string              `yaml:"group"`
		Version   string              `yaml:"version"`
		Resource  string              `yaml:"resource"`
		Label     string              `yaml:"label"`
		Source    string              `yaml:"source"`
		Overrides []apiresources.Step `yaml:"overrides"`
	}
	require.NoError(t, yaml.Unmarshal(buf.Bytes(), &got))
	assert.Len(t, got, len(tbl.Entries()))

	var found bool
	for _, e := range got {
		if e.Key != "apps/v1/deployments" {
			continue
		}
		found = true
		assert.Equal(t, "apps", e.Group)
		assert.Equal(t, "v1", e.Version)
		assert.Equal(t, "deployments", e.Resource)
		assert.Equal(t, "ignored", e.Label)
		assert.Equal(t, "cli", e.Source)
		assert.Equal(t, []apiresources.Step{
			{Source: apiresources.SourceStatic, Label: apiresources.Known},
			{Source: apiresources.SourceCLI, Label: apiresources.Ignored},
		}, e.Overrides)
	}
	assert.True(t, found)
}
```

- [ ] **Step 2: Run the test and confirm it fails**

Run: `go test ./internal/apiresources/...`
Expected: FAIL with `undefined: apiresources.ParseFormat`.

- [ ] **Step 3: Write the implementation**

```go
package apiresources

import (
	"fmt"
	"io"
	"text/tabwriter"

	"gopkg.in/yaml.v3"
)

// Format selects the output of Write.
type Format string

const (
	FormatTable Format = "table"
	FormatYAML  Format = "yaml"
)

// ParseFormat parses "table" or "yaml".
func ParseFormat(raw string) (Format, error) {
	switch f := Format(raw); f {
	case FormatTable, FormatYAML:
		return f, nil
	}
	return "", fmt.Errorf("invalid output format %q: expected table or yaml", raw)
}

// Write prints every table entry, sorted by key.
func Write(w io.Writer, t *Table, f Format) error {
	switch f {
	case FormatTable:
		return writeTable(w, t)
	case FormatYAML:
		return writeYAML(w, t)
	}
	return fmt.Errorf("unsupported output format %q", f)
}

func writeTable(w io.Writer, t *Table) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "GROUP\tVERSION\tRESOURCE\tLABEL\tSOURCE")
	for _, e := range t.Entries() {
		group := e.Key.Group
		if group == "" {
			group = "core"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", group, e.Key.Version, e.Key.Resource, e.Label, e.Source)
	}
	return tw.Flush()
}

type yamlEntry struct {
	Key       string `yaml:"key"`
	Group     string `yaml:"group"`
	Version   string `yaml:"version"`
	Resource  string `yaml:"resource"`
	Label     Label  `yaml:"label"`
	Source    Source `yaml:"source"`
	Overrides []Step `yaml:"overrides"`
}

func writeYAML(w io.Writer, t *Table) error {
	entries := t.Entries()
	out := make([]yamlEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, yamlEntry{
			Key:       e.Key.String(),
			Group:     e.Key.Group,
			Version:   e.Key.Version,
			Resource:  e.Key.Resource,
			Label:     e.Label,
			Source:    e.Source,
			Overrides: e.Chain,
		})
	}
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	if err := enc.Encode(out); err != nil {
		return err
	}
	return enc.Close()
}
```

- [ ] **Step 4: Run the tests and confirm they pass**

Run: `go test ./internal/apiresources/...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/apiresources/list.go internal/apiresources/list_test.go
git commit -m "feat(apiresources): add table and yaml listing"
```

---

### Task 4: CLI flags, environment overrides and `--list-api-resources`

**Files:**
- Create: `cmd/apiresources.go`
- Modify: `cmd/main.go` (variable declarations, flag definitions, and the block right after `ctrl.SetLogger(...)`)
- Test: `cmd/apiresources_test.go` (`package main`)

**Interfaces:**
- Consumes: `apiresources.NewDefaultTable`, `SetAll`, `ParseOverrideList`, `ParseFormat`, `Write`, `Source*`, `Format`.
- Produces, in package `main`:
  - `type stringListFlag []string`
  - `const apiResourceOverridesEnv = "API_RESOURCE_OVERRIDES"`
  - `func buildAPIResourceTable(cli []string, env string) (*apiresources.Table, error)`
  - `func validateAPIResourceFlags(list, outputSet bool, output string, interval time.Duration) (apiresources.Format, error)`
  - `func isFlagSet(fs *flag.FlagSet, name string) bool`
  - main-scope variables used by Task 7: `apiTable *apiresources.Table`, `apiResourceCheck bool`, `apiResourceScanInterval time.Duration`

- [ ] **Step 1: Write the failing test**

```go
package main

import (
	"flag"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/emeland/k8s-model/internal/apiresources"
)

func TestStringListFlag_CollectsRepeats(t *testing.T) {
	var f stringListFlag
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.Var(&f, "set-api-resource", "")
	require.NoError(t, fs.Parse([]string{"--set-api-resource", "a/v1/x=ignored", "--set-api-resource=b/v1/y=reported"}))
	assert.Equal(t, stringListFlag{"a/v1/x=ignored", "b/v1/y=reported"}, f)
}

func TestBuildAPIResourceTable_EnvBeatsCLI(t *testing.T) {
	tbl, err := buildAPIResourceTable(
		[]string{"foo.io/v1/bars=ignored", "foo.io/v1/bazs=ignored"},
		" foo.io/v1/bars=ignored, foo.io/v1/bars=reported ,",
	)
	require.NoError(t, err)

	k, _ := apiresources.ParseKey("foo.io/v1/bars")
	label, source := tbl.Lookup(k)
	assert.Equal(t, apiresources.Reported, label)
	assert.Equal(t, apiresources.SourceEnv, source)

	k, _ = apiresources.ParseKey("foo.io/v1/bazs")
	label, source = tbl.Lookup(k)
	assert.Equal(t, apiresources.Ignored, label)
	assert.Equal(t, apiresources.SourceCLI, source)
}

func TestBuildAPIResourceTable_EmptyEnv(t *testing.T) {
	tbl, err := buildAPIResourceTable(nil, "")
	require.NoError(t, err)
	assert.Equal(t, len(apiresources.NewDefaultTable().Entries()), len(tbl.Entries()))
}

func TestBuildAPIResourceTable_ErrorsNameTheSource(t *testing.T) {
	_, err := buildAPIResourceTable([]string{"bad"}, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--set-api-resource")

	_, err = buildAPIResourceTable(nil, "foo.io/v1/bars=maybe")
	require.Error(t, err)
	assert.Contains(t, err.Error(), apiResourceOverridesEnv)
}

func TestValidateAPIResourceFlags(t *testing.T) {
	f, err := validateAPIResourceFlags(false, false, "table", 10*time.Minute)
	require.NoError(t, err)
	assert.Equal(t, apiresources.FormatTable, f)

	f, err = validateAPIResourceFlags(true, true, "yaml", 0)
	require.NoError(t, err)
	assert.Equal(t, apiresources.FormatYAML, f)

	_, err = validateAPIResourceFlags(false, true, "yaml", time.Minute)
	assert.ErrorContains(t, err, "--list-api-resources")

	_, err = validateAPIResourceFlags(true, true, "json", time.Minute)
	assert.ErrorContains(t, err, "--api-resources-output")

	_, err = validateAPIResourceFlags(false, false, "table", -time.Second)
	assert.ErrorContains(t, err, "--api-resource-scan-interval")
}

func TestIsFlagSet(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.String("api-resources-output", "table", "")
	fs.Bool("other", false, "")
	require.NoError(t, fs.Parse([]string{"--other"}))
	assert.False(t, isFlagSet(fs, "api-resources-output"))
	require.NoError(t, fs.Parse([]string{"--api-resources-output=table"}))
	assert.True(t, isFlagSet(fs, "api-resources-output"))
}
```

- [ ] **Step 2: Run the test and confirm it fails**

Run: `go test ./cmd/...`
Expected: FAIL with `undefined: stringListFlag`, among others.

- [ ] **Step 3: Write `cmd/apiresources.go`**

```go
package main

import (
	"flag"
	"fmt"
	"strings"
	"time"

	"gitlab.com/emeland/k8s-model/internal/apiresources"
)

// apiResourceOverridesEnv holds comma-separated "<key>=<label>" overrides
// that are applied after all --set-api-resource flags (highest precedence).
const apiResourceOverridesEnv = "API_RESOURCE_OVERRIDES"

// stringListFlag collects every occurrence of a repeatable flag.
type stringListFlag []string

func (f *stringListFlag) String() string { return strings.Join(*f, ",") }

func (f *stringListFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}

// buildAPIResourceTable applies, in order: the static table, the CLI
// overrides, then the env overrides.
func buildAPIResourceTable(cli []string, env string) (*apiresources.Table, error) {
	t := apiresources.NewDefaultTable()
	if err := t.SetAll(cli, apiresources.SourceCLI); err != nil {
		return nil, fmt.Errorf("--set-api-resource: %w", err)
	}
	if err := t.SetAll(apiresources.ParseOverrideList(env), apiresources.SourceEnv); err != nil {
		return nil, fmt.Errorf("%s: %w", apiResourceOverridesEnv, err)
	}
	return t, nil
}

// validateAPIResourceFlags checks flag combinations and returns the output format.
func validateAPIResourceFlags(list, outputSet bool, output string, interval time.Duration) (apiresources.Format, error) {
	if outputSet && !list {
		return "", fmt.Errorf("--api-resources-output requires --list-api-resources")
	}
	if interval < 0 {
		return "", fmt.Errorf("--api-resource-scan-interval must not be negative, got %s", interval)
	}
	f, err := apiresources.ParseFormat(output)
	if err != nil {
		return "", fmt.Errorf("--api-resources-output: %w", err)
	}
	return f, nil
}

// isFlagSet reports whether name was given explicitly on the command line.
func isFlagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}
```

- [ ] **Step 4: Run the tests and confirm they pass**

Run: `go test ./cmd/...`
Expected: PASS

- [ ] **Step 5: Wire the flags into `cmd/main.go`**

Add these declarations next to `var crdChecklistRaw string`:

```go
	var setAPIResources stringListFlag
	var listAPIResources bool
	var apiResourcesOutput string
	var apiResourceCheck bool
	var apiResourceScanInterval time.Duration
```

Add these flag definitions directly after the `crd-checklist` flag:

```go
	flag.Var(&setAPIResources, "set-api-resource",
		"Override the classification of an API resource: <group/version/resource>=<known|ignored|reported>. "+
			"Core resources are written v1/<resource>; version and resource may be '*'. Repeatable; "+
			"overridden by "+apiResourceOverridesEnv+".")
	flag.BoolVar(&listAPIResources, "list-api-resources", false,
		"Print the API resource classification table after applying all configuration, then exit.")
	flag.StringVar(&apiResourcesOutput, "api-resources-output", "table",
		"Output format for --list-api-resources: table or yaml.")
	flag.BoolVar(&apiResourceCheck, "api-resource-check",
		envOrDefault("FEATURE_API_RESOURCE_CHECK", "true") == "true",
		"Report API resources served by the cluster that the sensor neither maps nor ignores.")
	flag.DurationVar(&apiResourceScanInterval, "api-resource-scan-interval", 10*time.Minute,
		"How often to re-run API resource discovery. 0 scans only at startup.")
```

Directly after `ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))`, and before anything that touches the cluster, insert:

```go
	apiFormat, err := validateAPIResourceFlags(listAPIResources,
		isFlagSet(flag.CommandLine, "api-resources-output"), apiResourcesOutput, apiResourceScanInterval)
	if err != nil {
		setupLog.Error(err, "invalid API resource flags")
		os.Exit(1)
	}
	apiTable, err := buildAPIResourceTable(setAPIResources, os.Getenv(apiResourceOverridesEnv))
	if err != nil {
		setupLog.Error(err, "invalid API resource overrides")
		os.Exit(1)
	}
	if listAPIResources {
		if err := apiresources.Write(os.Stdout, apiTable, apiFormat); err != nil {
			setupLog.Error(err, "unable to list API resources")
			os.Exit(1)
		}
		os.Exit(0)
	}
	_ = apiTable // consumed by the API resource check (Task 7)
```

Then add `"gitlab.com/emeland/k8s-model/internal/apiresources"` to the imports. The later `mgr, err := ctrl.NewManager(...)` stays valid, because `mgr` is still a new variable. Run `go build ./cmd/...` to confirm.

- [ ] **Step 6: Verify the binary offline**

Run:
```bash
BIN=$(mktemp -d)/sensor && go build -o "$BIN" ./cmd && \
KUBECONFIG=/nonexistent "$BIN" --list-api-resources > "$BIN.out"; echo "exit=$?"; head -5 "$BIN.out"; \
KUBECONFIG=/nonexistent API_RESOURCE_OVERRIDES="cert-manager.io/*/*=ignored" "$BIN" --list-api-resources --api-resources-output=yaml | grep -A6 "cert-manager.io/\*/\*"; \
KUBECONFIG=/nonexistent "$BIN" --set-api-resource foo.io/v1/x=known; echo "exit=$?"; \
KUBECONFIG=/nonexistent "$BIN" --api-resources-output=yaml; echo "exit=$?"
```

Expected:
- **First command:** prints a `GROUP VERSION RESOURCE LABEL SOURCE` header and rows, then `exit=0`, with no kubeconfig error.
- **Second command:** prints a YAML entry with `source: env`.
- **Third and fourth commands:** each logs an error and prints `exit=1`.

- [ ] **Step 7: Commit**

```bash
git add cmd/apiresources.go cmd/apiresources_test.go cmd/main.go
git commit -m "feat(cmd): add --set-api-resource, API_RESOURCE_OVERRIDES and --list-api-resources"
```

---

### Task 5: Keep the `known` entries in sync with the registered controllers

**Files:**
- Create: `cmd/mapped_resources.go`
- Modify: `cmd/main.go`, replacing the inline `workloads`, `apiResources`, `rbacBindings` and `rbacRoles` slices
- Test: `cmd/mapped_resources_test.go`

**Interfaces:**
- Consumes: `apiresources.NewDefaultTable`, `Lookup`, `Entries`, `Key`, `Known`.
- Produces, in package `main`:
  - `var workloadControllers []workloadSpec`
  - `var apiInstanceControllers []apiInstanceSpec`
  - `var rbacBindingControllers []rbacSpec`
  - `var rbacRoleControllers []rbacSpec`
  - `var otherMappedObjects []client.Object`
  - `func mappedObjects() []client.Object`

- [ ] **Step 1: Write the failing test**

```go
package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	"gitlab.com/emeland/k8s-model/internal/apiresources"
)

func mappedKeys(t *testing.T) map[apiresources.Key]bool {
	t.Helper()
	keys := map[apiresources.Key]bool{}
	for _, obj := range mappedObjects() {
		gvk, err := apiutil.GVKForObject(obj, scheme)
		require.NoError(t, err)
		plural, _ := meta.UnsafeGuessKindToResource(gvk)
		keys[apiresources.Key{Group: gvk.Group, Version: gvk.Version, Resource: plural.Resource}] = true
	}
	return keys
}

func TestMappedObjectsAreKnown(t *testing.T) {
	tbl := apiresources.NewDefaultTable()
	for k := range mappedKeys(t) {
		label, _ := tbl.Lookup(k)
		assert.Equal(t, apiresources.Known, label, "mapped resource %s must be labeled known in DefaultEntries", k)
	}
}

func TestKnownEntriesAreMapped(t *testing.T) {
	keys := mappedKeys(t)
	for _, e := range apiresources.NewDefaultTable().Entries() {
		if e.Label == apiresources.Known {
			assert.True(t, keys[e.Key], "known entry %s has no controller in mappedObjects()", e.Key)
		}
	}
}
```

- [ ] **Step 2: Run the test and confirm it fails**

Run: `go test ./cmd/...`
Expected: FAIL with `undefined: mappedObjects`.

- [ ] **Step 3: Write `cmd/mapped_resources.go`**

```go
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
```

- [ ] **Step 4: Use the package vars in `cmd/main.go`**

Delete the inline `workloads := []struct{...}{...}` literal, and change its loop to `for _, w := range workloadControllers {`. The loop body is unchanged.

Delete `apiResources := []struct{...}{...}`, and change its loop to `for _, a := range apiInstanceControllers {`.

Delete `rbacBindings := []struct{...}{...}`. Change `make([]*controller.RoleBindingReconciler, 0, len(rbacBindings))` to `len(rbacBindingControllers)`, and change the loop to `for _, rb := range rbacBindingControllers {`.

Delete `rbacRoles := []struct{...}{...}`, and change its loop to `for _, rr := range rbacRoleControllers {`.

Then remove any imports from `main.go` that are now unused (probably `appsv1`, `batchv1`, `networkingv1` and `rbacv1`; keep `corev1` if it is still used). `go build` lists them.

- [ ] **Step 5: Run the tests and the build, and confirm they pass**

Run: `go build ./... && go vet ./cmd/... && go test ./cmd/...`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add cmd/mapped_resources.go cmd/mapped_resources_test.go cmd/main.go
git commit -m "refactor(cmd): extract controller tables and enforce known API resources"
```

---

### Task 6: Classify discovery results and reconcile findings

**Files:**
- Create: `internal/apiresources/finding.go`, `internal/apiresources/reporter.go`, `internal/apiresources/scanner.go`
- Test: `internal/apiresources/reporter_test.go`, `internal/apiresources/scanner_test.go`

**Interfaces:**
- Consumes: `Table`, `Lookup`, `Key`, `Reported` from Tasks 1–2.
- Produces:
  - `const FindingKind = "UnknownK8sAPIResource"`
  - `const FindingTypeDisplayName = "Unknown K8s API resource"`
  - `func FindingTypeID() uuid.UUID`
  - `func FindingID(Key) uuid.UUID`
  - `func RegisterFindingType(model.Model) error`
  - `type Resource struct{ Key Key; Kind string; Namespaced bool }`
  - `func Classify(*Table, []*metav1.APIResourceList) []Resource`
  - `type Reporter`
  - `func NewReporter(log logr.Logger, m model.Model, t *Table, fallbackNodeID uuid.UUID) *Reporter`
  - `func (*Reporter) Apply(lists []*metav1.APIResourceList, discoveryErr error)`
  - `func (*Reporter) ReportWithContext(uuid.UUID)`
  - `func (*Reporter) ReportFallback()`
  - `func (*Reporter) ClearContext()`

  All `Reporter` methods are safe to call on a nil `*Reporter`.
  - `type Scanner struct{ Reporter *Reporter; Discovery discovery.DiscoveryInterface; Interval time.Duration }`
  - `func (*Scanner) ScanOnce()`
  - `func (*Scanner) Start(context.Context) error`

- [ ] **Step 1: Write the failing reporter test**

```go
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
```

- [ ] **Step 2: Run the test and confirm it fails**

Run: `go test ./internal/apiresources/...`
Expected: FAIL with `undefined: apiresources.Classify`.

- [ ] **Step 3: Write `finding.go`**

```go
package apiresources

import (
	"fmt"

	"github.com/google/uuid"
	"go.emeland.io/modelsrv/pkg/model"
	"go.emeland.io/modelsrv/pkg/model/common"
	"go.emeland.io/modelsrv/pkg/model/finding"
)

const (
	// FindingKind is the FindingType kind for unknown API resources.
	FindingKind = "UnknownK8sAPIResource"
	// FindingTypeDisplayName is the FindingType's display name.
	FindingTypeDisplayName = "Unknown K8s API resource"
)

// FindingTypeID returns the deterministic FindingType UUID.
func FindingTypeID() uuid.UUID {
	return finding.TypeIDForKind(finding.FindingKind(FindingKind))
}

// FindingID returns the deterministic Finding UUID for k, so re-scans upsert.
func FindingID(k Key) uuid.UUID {
	return uuid.NewSHA1(FindingTypeID(), []byte(k.String()))
}

// RegisterFindingType adds the FindingType to m unless it already exists.
func RegisterFindingType(m model.Model) error {
	id := FindingTypeID()
	if m.GetFindingTypeById(id) != nil {
		return nil
	}
	ft := finding.NewFindingType(id)
	ft.SetDisplayName(FindingTypeDisplayName)
	ft.SetDescription("The cluster serves an API resource that the k8s sensor neither maps to the EmELand model nor ignores.")
	return m.AddFindingType(ft)
}

func newFinding(r Resource, subject common.ResourceRef) finding.Finding {
	scope := "cluster-scoped"
	if r.Namespaced {
		scope = "namespaced"
	}
	f := finding.NewFinding(FindingID(r.Key))
	f.SetFindingTypeById(FindingTypeID())
	f.SetDisplayName(FindingTypeDisplayName + ": " + r.Key.String())
	f.SetDescription(fmt.Sprintf(
		"The cluster serves the %s resource %s (kind %s), which the k8s sensor does not map to the EmELand model. "+
			"To ignore it, run the sensor with --set-api-resource %s=ignored.",
		scope, r.Key, r.Kind, r.Key,
	))
	f.SetResources([]*common.ResourceRef{{ResourceId: subject.ResourceId, ResourceType: subject.ResourceType}})
	return f
}
```

- [ ] **Step 4: Write `reporter.go`**

```go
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
```

- [ ] **Step 5: Run the reporter tests and confirm they pass**

Run: `go test ./internal/apiresources/...`
Expected: PASS

- [ ] **Step 6: Write the failing scanner test**

```go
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
	go func() { done <- (&apiresources.Scanner{Reporter: r, Discovery: d, Interval: 10 * time.Millisecond}).Start(ctx) }()

	d.set(rl("foo.io/v1", res("widgets", "Widget", true)))
	assert.Eventually(t, func() bool { return len(findingKeys(t, m)) == 1 }, 2*time.Second, 10*time.Millisecond)

	cancel()
	assert.NoError(t, <-done)
}
```

- [ ] **Step 7: Run the test and confirm it fails**

Run: `go test ./internal/apiresources/...`
Expected: FAIL with `undefined: apiresources.Scanner`.

- [ ] **Step 8: Write `scanner.go`**

```go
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
```

- [ ] **Step 9: Run all package tests with the race detector and confirm they pass**

Run: `go test -race ./internal/apiresources/...`
Expected: PASS

- [ ] **Step 10: Commit**

```bash
git add internal/apiresources/finding.go internal/apiresources/reporter.go internal/apiresources/scanner.go internal/apiresources/reporter_test.go internal/apiresources/scanner_test.go
git commit -m "feat(apiresources): report unknown API resources as findings with periodic rescan"
```

---

### Task 7: Wire it in (shared discovery, Namespace lifecycle, manager runnable)

**Files:**
- Modify: `internal/crdcheck/crdcheck.go` (`Check`, lines 127–226)
- Modify: `internal/controller/namespace_controller.go` (struct at lines 43–53, Reconcile at lines 78–81 and 117–122, fallback at lines 136–177)
- Modify: `internal/controller/namespace_controller_test.go` (lines 223 and 313, plus a new spec)
- Modify: `cmd/main.go` (`runCRDCheck`, the NamespaceReconciler setup, `mustRegisterFindingTypes`)
- Test: `internal/crdcheck/crdcheck_test.go` (add a test)

**Interfaces:**
- Consumes: `apiresources.NewReporter`, `Reporter.Apply`, `Scanner`, `RegisterFindingType` from Task 6; `apiTable`, `apiResourceCheck`, `apiResourceScanInterval` from Task 4.
- Produces:
  - `func crdcheck.CheckResources(log logr.Logger, groups []*metav1.APIGroup, lists []*metav1.APIResourceList, err error, checklist []CRDEntry) CheckResult`
  - `type controller.ClusterSubjectReporter interface{ ReportWithContext(uuid.UUID); ReportFallback(); ClearContext() }`
  - `NamespaceReconciler.Reporters []ClusterSubjectReporter`, which replaces `CRDReporter`
  - `func controller.SetupClusterSubjectFallback(mgr ctrl.Manager, reporters []ClusterSubjectReporter) error`, which replaces `SetupCRDMissingFallback`

- [ ] **Step 1: Write the failing `crdcheck` test** (append it to `internal/crdcheck/crdcheck_test.go`)

```go
func TestCheckResources_UsesProvidedDiscoveryResult(t *testing.T) {
	checklist := []crdcheck.CRDEntry{
		{Group: "cert-manager.io", Version: "v1", Resource: "certificates", DisplayName: "Certificate", Category: "CertManager"},
		{Group: "monitoring.coreos.com", Version: "v1", Resource: "servicemonitors", DisplayName: "ServiceMonitor", Category: "Prometheus"},
	}
	lists := []*metav1.APIResourceList{
		{GroupVersion: "cert-manager.io/v1", APIResources: []metav1.APIResource{{Name: "certificates"}}},
	}
	result := crdcheck.CheckResources(logr.Discard(), nil, lists, nil, checklist)
	assert.Len(t, result.Available, 1)
	assert.Len(t, result.Missing, 1)
	assert.Equal(t, "servicemonitors", result.Missing[0].Resource)
}
```

- [ ] **Step 2: Run the test and confirm it fails**

Run: `go test ./internal/crdcheck/...`
Expected: FAIL with `undefined: crdcheck.CheckResources`.

- [ ] **Step 3: Split out `CheckResources`**

In `internal/crdcheck/crdcheck.go`, replace the beginning of `Check`, from its signature down to and including the line `groups, resourceLists, err := client.ServerGroupsAndResources()`, with:

```go
// Check probes the cluster's discovery API for each entry in checklist.
// It does not fail on missing CRDs; those are returned in result.Missing.
func Check(ctx context.Context, log logr.Logger, client discovery.DiscoveryInterface, checklist []CRDEntry) CheckResult {
	groups, resourceLists, err := client.ServerGroupsAndResources()
	return CheckResources(log, groups, resourceLists, err, checklist)
}

// CheckResources evaluates checklist against a discovery result the caller
// already fetched, so one ServerGroupsAndResources call can serve several checks.
func CheckResources(
	log logr.Logger,
	groups []*metav1.APIGroup,
	resourceLists []*metav1.APIResourceList,
	err error,
	checklist []CRDEntry,
) CheckResult {
	var result CheckResult
	if log.GetSink() == nil {
		log = logr.Discard()
	}
	log = log.WithName("crdcheck")

	log.Info("probing discovery API for expected CRDs",
		"checklistSize", len(checklist),
		"checklist", crdEntryStrings(checklist),
	)
```

The rest of the old body is unchanged: it starts at `log.Info("ServerGroupsAndResources returned", ...` and ends at `return result`, and it now forms the body of `CheckResources`.

- [ ] **Step 4: Run the `crdcheck` tests and confirm they pass**

Run: `go test ./internal/crdcheck/...`
Expected: PASS, including all existing `Check` tests.

- [ ] **Step 5: Write the failing Namespace test**

In `internal/controller/namespace_controller_test.go`, replace `CRDReporter: reporter,` at both line 223 and line 313 with:

```go
			Reporters:   []ClusterSubjectReporter{reporter},
```

Then add this spec inside the same `Describe` block as the kube-system CRD test at line ~195. Add `"gitlab.com/emeland/k8s-model/internal/apiresources"` and `metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"` to the imports if they are not already there.

```go
	It("should attach UnknownK8sAPIResource findings to the cluster Context", func() {
		ctx := context.Background()
		ksUID := uuid.New()
		ksNS := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: "kube-system", UID: types.UID(ksUID.String())},
		}
		b, err := backend.New()
		Expect(err).NotTo(HaveOccurred())

		apiReporter := apiresources.NewReporter(logr.Discard(), b.GetModel(), apiresources.NewDefaultTable(), uuid.New())
		apiReporter.Apply([]*metav1.APIResourceList{{
			GroupVersion: "foo.io/v1",
			APIResources: []metav1.APIResource{{Name: "widgets", Kind: "Widget", Namespaced: true}},
		}}, nil)

		r := &NamespaceReconciler{
			Client:    newFakeClient(ksNS),
			Scheme:    testScheme,
			Model:     b.GetModel(),
			Index:     NewNameIndex(),
			Reporters: []ClusterSubjectReporter{apiReporter},
		}
		_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "kube-system"}})
		Expect(err).NotTo(HaveOccurred())

		f := b.GetModel().GetFindingById(apiresources.FindingID(apiresources.Key{Group: "foo.io", Version: "v1", Resource: "widgets"}))
		Expect(f).NotTo(BeNil())
		Expect(f.GetResources()).To(HaveLen(1))
		Expect(f.GetResources()[0].ResourceId).To(Equal(ksUID))
		Expect(f.GetResources()[0].ResourceType).To(Equal(events.ContextResource))
	})
```

- [ ] **Step 6: Run the test and confirm it fails**

Run: `make test`
Expected: FAIL. The build fails with `unknown field Reporters in struct literal` and `undefined: ClusterSubjectReporter`.

- [ ] **Step 7: Generalize the `NamespaceReconciler`**

In `internal/controller/namespace_controller.go`:

1. Add this type above `NamespaceReconciler`:

```go
// ClusterSubjectReporter emits cluster-level findings that attach to the
// cluster Context (kube-system), or to the sensor Node when it is absent.
// Implemented by *crdcheck.Reporter and *apiresources.Reporter.
type ClusterSubjectReporter interface {
	ReportWithContext(clusterContextID uuid.UUID)
	ReportFallback()
	ClearContext()
}
```

2. In the struct, replace `CRDReporter *crdcheck.Reporter` with:

```go
	Reporters   []ClusterSubjectReporter
```

3. Replace `r.CRDReporter.ClearContext()` with:

```go
				for _, rep := range r.Reporters {
					rep.ClearContext()
				}
```

4. Replace the kube-system block that calls `r.CRDReporter.ReportWithContext(id)`, including its log line, with:

```go
	if ns.Name == "kube-system" {
		log.Info("kube-system modeled; attaching cluster-level findings to cluster Context",
			"clusterContextID", id.String(), "reporters", len(r.Reporters),
		)
		for _, rep := range r.Reporters {
			rep.ReportWithContext(id)
		}
	}
```

5. Replace the `crdMissingFallback` type, its `Start` method and `SetupCRDMissingFallback` with:

```go
// clusterSubjectFallback attaches cluster-level findings to the sensor Node
// when kube-system is not in the cluster (so there is no cluster Context).
type clusterSubjectFallback struct {
	Client    client.Client
	Reporters []ClusterSubjectReporter
}

// Start runs after the manager cache has synced. If kube-system exists,
// NamespaceReconciler attaches findings to the cluster Context; this only
// fires the Node fallback when that namespace is absent.
func (f *clusterSubjectFallback) Start(ctx context.Context) error {
	log := logr.FromContext(ctx).WithName("cluster-subject-fallback")
	ns := &corev1.Namespace{}
	if err := f.Client.Get(ctx, client.ObjectKey{Name: "kube-system"}, ns); err != nil {
		log.Info("kube-system not found after cache sync; attaching cluster-level findings to sensor Node",
			"err", err.Error(),
		)
		for _, rep := range f.Reporters {
			rep.ReportFallback()
		}
		return nil
	}
	log.Info("kube-system present after cache sync; NamespaceReconciler will attach cluster-level findings",
		"uid", string(ns.UID),
	)
	return nil
}

// SetupClusterSubjectFallback registers a runnable that falls back to the
// sensor Node when kube-system never appears. No-op without reporters.
func SetupClusterSubjectFallback(mgr ctrl.Manager, reporters []ClusterSubjectReporter) error {
	if len(reporters) == 0 {
		return nil
	}
	return mgr.Add(&clusterSubjectFallback{Client: mgr.GetClient(), Reporters: reporters})
}
```

6. Remove the now-unused `crdcheck` import from `namespace_controller.go`.

- [ ] **Step 8: Wire it all in `cmd/main.go`**

Replace `runCRDCheck` with these two functions. The rest-config logging moves into `newDiscoveryClient` unchanged.

```go
func newDiscoveryClient(mgr ctrl.Manager) (discovery.DiscoveryInterface, error) {
	log := setupLog.WithName("discovery")
	cfg := mgr.GetConfig()
	if cfg != nil {
		log.Info("creating discovery client",
			"host", cfg.Host,
			"apiPath", cfg.APIPath,
			"userAgent", cfg.UserAgent,
			"timeout", cfg.Timeout.String(),
			"insecure", cfg.Insecure,
			"qps", cfg.QPS,
			"burst", cfg.Burst,
			"hasBearerToken", cfg.BearerToken != "",
			"hasCertData", len(cfg.CertData) > 0,
			"hasCAData", len(cfg.CAData) > 0,
		)
	} else {
		log.Info("manager rest.Config is nil before discovery client creation")
	}
	return discovery.NewDiscoveryClientForConfig(cfg)
}

func runCRDCheck(
	emModel model.Model,
	crdChecklistRaw string,
	nodeID uuid.UUID,
	groups []*metav1.APIGroup,
	lists []*metav1.APIResourceList,
	discoveryErr error,
) *crdcheck.Reporter {
	log := setupLog.WithName("crdcheck")
	checklist := crdcheck.DefaultChecklist
	if crdChecklistRaw != "" {
		parsed, err := crdcheck.ParseChecklist(crdChecklistRaw)
		if err != nil {
			log.Error(err, "unable to parse --crd-checklist", "raw", crdChecklistRaw)
			os.Exit(1)
		}
		checklist = parsed
		log.Info("using --crd-checklist override", "raw", crdChecklistRaw, "parsed", len(checklist))
	} else {
		log.Info("using default CRD checklist", "size", len(checklist))
	}
	crdResult := crdcheck.CheckResources(log, groups, lists, discoveryErr, checklist)
	crdcheck.Log(log, crdResult)
	return crdcheck.NewReporter(log, emModel, crdResult, nodeID)
}

func setupAPIResourceCheck(
	mgr ctrl.Manager,
	emModel model.Model,
	table *apiresources.Table,
	disc discovery.DiscoveryInterface,
	interval time.Duration,
	nodeID uuid.UUID,
	lists []*metav1.APIResourceList,
	discoveryErr error,
) *apiresources.Reporter {
	reporter := apiresources.NewReporter(setupLog, emModel, table, nodeID)
	reporter.Apply(lists, discoveryErr)
	if err := mgr.Add(&apiresources.Scanner{Reporter: reporter, Discovery: disc, Interval: interval}); err != nil {
		setupLog.Error(err, "unable to add API resource scanner")
		os.Exit(1)
	}
	setupLog.Info("API resource check enabled", "scanInterval", interval.String())
	return reporter
}
```

Replace the line `crdReporter := runCRDCheck(mgr, emModel, crdChecklistRaw, sensorID.NodeID)`, together with the comment above it, with:

```go
	// One discovery fetch at startup feeds both cluster-level checks. Their
	// findings are emitted later: on the cluster Context once kube-system is
	// modeled, or on the sensor Node if that namespace never appears.
	var clusterReporters []controller.ClusterSubjectReporter
	discoveryClient, err := newDiscoveryClient(mgr)
	if err != nil {
		setupLog.Error(err, "unable to create discovery client; CRD and API resource checks disabled")
	} else {
		groups, lists, discoveryErr := discoveryClient.ServerGroupsAndResources()
		clusterReporters = append(clusterReporters,
			runCRDCheck(emModel, crdChecklistRaw, sensorID.NodeID, groups, lists, discoveryErr))
		if apiResourceCheck {
			clusterReporters = append(clusterReporters, setupAPIResourceCheck(mgr, emModel, apiTable,
				discoveryClient, apiResourceScanInterval, sensorID.NodeID, lists, discoveryErr))
		} else {
			setupLog.Info("API resource check disabled")
		}
	}
```

Remove the `_ = apiTable` placeholder added in Task 4.

In the `NamespaceReconciler` literal, replace `CRDReporter: crdReporter,` with `Reporters:   clusterReporters,`. Replace the `controller.SetupCRDMissingFallback(mgr, crdReporter)` call and its error message with:

```go
	if err = controller.SetupClusterSubjectFallback(mgr, clusterReporters); err != nil {
		setupLog.Error(err, "unable to set up cluster-level finding fallback")
		os.Exit(1)
	}
```

Append to `mustRegisterFindingTypes`:

```go
	if err := apiresources.RegisterFindingType(emModel); err != nil {
		setupLog.Error(err, "unable to register API resource finding type")
		os.Exit(1)
	}
```

Add the import `metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"` if it is missing, then run `go build ./...` and fix any unused imports.

- [ ] **Step 9: Run the full test suite and the linter, and confirm they pass**

Run: `go build ./... && make test && make lint`
Expected: PASS. If `make lint` doesn't exist, run `golangci-lint run ./...` instead.

- [ ] **Step 10: Commit**

```bash
git add internal/crdcheck internal/controller/namespace_controller.go internal/controller/namespace_controller_test.go cmd/main.go
git commit -m "feat: wire API resource check with shared discovery and cluster-subject reporters"
```

---

### Task 8: Helm chart and documentation

**Files:**
- Modify: `charts/modelsrv-k8s-sensor/values.yaml` (`manager:` block, lines 33–49)
- Modify: `charts/modelsrv-k8s-sensor/values.schema.json` (`manager` required list and properties)
- Modify: `charts/modelsrv-k8s-sensor/templates/deployment.yaml` (`args:` list, lines 42–60)
- Modify: `charts/modelsrv-k8s-sensor/README.md`, `README.md`

**Interfaces:**
- Consumes: the flag names from Task 4.
- Produces:
  - `manager.apiResourceCheck` (bool, default `true`)
  - `manager.apiResourceScanInterval` (string, default `"10m"`)
  - `manager.apiResources` (map from key to label, default `{}`)

- [ ] **Step 1: Write the failing render check**

Run:
```bash
helm template t charts/modelsrv-k8s-sensor \
  --set-json 'manager.apiResources={"cert-manager.io/*/*":"ignored","foo.io/v1/bars":"reported"}' \
  --set manager.apiResourceCheck=false --set manager.apiResourceScanInterval=5m \
  | grep -E 'set-api-resource|api-resource-check|api-resource-scan-interval'
```
Expected: FAIL. The schema rejects the values (`additionalProperties`), or grep finds nothing.

- [ ] **Step 2: Add the values**

Append to the `manager:` block in `values.yaml`:

```yaml
  # Report API resources served by the cluster that the sensor neither maps nor ignores.
  apiResourceCheck: true
  # Re-scan period for the API resource check (Go duration); "0" scans only at startup.
  apiResourceScanInterval: "10m"
  # Overrides of the API resource classification table: <group/version/resource>: known|ignored|reported.
  # Core resources are written v1/<resource>; version and resource may be "*".
  # The API_RESOURCE_OVERRIDES env var still takes precedence over these.
  apiResources: {}
```

- [ ] **Step 3: Extend the schema**

In `values.schema.json`, under `manager`, add `"apiResourceCheck"`, `"apiResourceScanInterval"` and `"apiResources"` to `required`, and add to `properties`:

```json
        "apiResourceCheck": { "type": "boolean" },
        "apiResourceScanInterval": {
          "type": "string",
          "pattern": "^(0|([0-9]+(\\.[0-9]+)?(ns|us|µs|ms|s|m|h))+)$",
          "description": "Go duration between API resource re-scans; 0 scans only at startup"
        },
        "apiResources": {
          "type": "object",
          "description": "API resource classification overrides: <group/version/resource> -> label",
          "additionalProperties": { "type": "string", "enum": ["known", "ignored", "reported"] }
        },
```

- [ ] **Step 4: Render the args**

In `templates/deployment.yaml`, after the `metricsSecure` block in `args:`, add:

```yaml
            {{- if not .Values.manager.apiResourceCheck }}
            - --api-resource-check=false
            {{- end }}
            - --api-resource-scan-interval={{ .Values.manager.apiResourceScanInterval }}
            {{- range $key, $label := .Values.manager.apiResources }}
            - {{ printf "--set-api-resource=%s=%s" $key $label | quote }}
            {{- end }}
```

- [ ] **Step 5: Run the render check and the lint, and confirm they pass**

Run the command from Step 1, then `make helm-lint`.

Expected output from Step 1, with map keys rendered in sorted order:
```
            - --api-resource-check=false
            - --api-resource-scan-interval=5m
            - "--set-api-resource=cert-manager.io/*/*=ignored"
            - "--set-api-resource=foo.io/v1/bars=reported"
```
`helm-lint` should pass. Also run `helm template t charts/modelsrv-k8s-sensor --set-json 'manager.apiResources={"foo.io/v1/bars":"maybe"}'` and expect a schema error.

- [ ] **Step 6: Document the feature**

In `README.md`, insert this section after `## Helm Release Scanning` and before `## Authors`:

````markdown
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
````

In `charts/modelsrv-k8s-sensor/README.md`, add a subsection before `## Upgrading`:

````markdown
### API resource check

| Value | Default | Description |
|---|---|---|
| `manager.apiResourceCheck` | `true` | Report API resources the sensor neither maps nor ignores |
| `manager.apiResourceScanInterval` | `"10m"` | Re-scan period; `"0"` scans only at startup |
| `manager.apiResources` | `{}` | Classification overrides, rendered as `--set-api-resource` args |

```yaml
manager:
  apiResources:
    "cert-manager.io/*/*": ignored
    "monitoring.coreos.com/v1/servicemonitors": reported
```

`API_RESOURCE_OVERRIDES` set on the Deployment (e.g. `kubectl set env`) takes
precedence over these values.
````

- [ ] **Step 7: Commit**

```bash
git add charts/modelsrv-k8s-sensor README.md
git commit -m "feat(chart): expose API resource check values and document the feature"
```
