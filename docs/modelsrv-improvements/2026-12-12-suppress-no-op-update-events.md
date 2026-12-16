# Suppress No-Op Update Events in modelsrv — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When a producer adds a resource that is already in the model with the same content, the model stores it but emits no `UpdateOperation` event.

**Architecture:** A new internal package `pkg/model/internal/contentequal` compares two resources by content using reflection. It ignores unexported fields (event sink, registration flag), compares annotations by key/value, and compares a resource embedded in a `*Ref` by ID only. `AddFinding` uses it to skip the event for unchanged findings (Phase 1). Phase 2 extends the same check to every other `Add*` (via `addEventEnabled`) and to the generated setters. Phase 2 is gated on a maintainer decision, because event filters currently react to those redundant events.

**Tech Stack:** Go 1.27.4, module `go.emeland.io/modelsrv`, testify (plain `go test`) and Ginkgo/Gomega (existing suites), code generator in `tools/gen`.

**Spec:** No separate spec. The problem statement and its evidence are in "Background" below.

## Background

Two places in `pkg/model/structure.go` decide the event operation for `Add*` by existence alone:

- `AddFinding` (around line 904): if the ID exists, `op = events.UpdateOperation`, then `m.sink.Receive(...)` always runs.
- `addEventEnabled` (around line 501), used by every other `Add*`: same logic.

Generated setters in `tools/gen/type.tmpl` (around lines 76–83) also emit `UpdateOperation` on every call, even if the value is unchanged.

Effect seen in `modelsrv-k8s-sensor`: periodic scanners and controller reconciles re-add unchanged findings, Contexts and Nodes. Each re-add produces an Update event, and that event goes to every subscriber and replication peer. The sensor can avoid this on its side by comparing before re-adding, but every producer would need the same logic. `annotations.Add` (`pkg/model/annotations/annotations.go:36`) already returns early when the value is unchanged. This plan applies the same rule to the model.

## Global Constraints

- Module `go.emeland.io/modelsrv`, `go 1.27.4`.
- Start from current `main`. The local checkout used to write this plan was at `e596576` (v0.15.0-5). `AddFinding` there is identical to the released v0.16.0.
- A re-add of an unchanged object **still replaces the stored object and registers it** (`Register(m.sink)`). Only the event is skipped. Callers keep using the object they passed in, and `Get*ById` returns it (existing tests such as `TestAddUpdatesExistingResource` and the Node CRUD test depend on this).
- Create and Delete events are unchanged.
- An object whose content cannot be compared (func, chan or unsafe-pointer fields that are non-nil) counts as changed. If equality is in doubt, emit the event.
- Run `make test` before every commit. It runs generate, fmt, vet and all tests.

## Review Focus

1. **Event filters that rely on redundant Updates.** `pkg/eventfilter/resolvefindings` deletes a finding when a Create or Update event arrives for a resource that the finding cites in `Resources[1:]`. It never looks at finding events. A finding added while the cited resource already exists is therefore only resolved by a later event for that resource, and today that event is often a redundant re-add. Phase 1 does not touch non-finding events. Phase 2 is gated on decision D1 for this reason.
2. **Resolved vs. ID-only refs.** A `FindingTypeRef` with the resolved `FindingType` set and one with only `FindingTypeId` set compare as *different*, even with the same ID. That is conservative (one extra event). The behavior is pinned in a test, so changing it later is deliberate.
3. **Order of `Resources`.** Reordered resource refs count as a change. This is pinned in a test.
4. **Cycles.** Annotations hold a back-pointer to their owner, and refs embed resolved resources. Both are cut by the `keyValues` and `identified` rules. A new field type with a cycle outside these rules would make `Equal` loop forever. A test with an owner back-pointer pins the annotations case.
5. **Index maintenance.** `AddFinding` unindexes the old finding and indexes the new one. Unchanged content must leave `GetFindingsReferencingResource` correct. A test checks this after a changed subject and after a no-op re-add.

---

## Phase 1: findings (safe to ship alone)

### Task 1: `contentequal` package

**Files:**
- Create: `pkg/model/internal/contentequal/contentequal.go`
- Test: `pkg/model/internal/contentequal/contentequal_test.go`

**Interfaces:**
- Produces: `func Equal(a, b any) bool`. It is importable from `pkg/model` and every `pkg/model/<sub>` package (Go `internal` rule).

- [ ] **Step 1: Write the failing tests**

```go
package contentequal_test

import (
	"iter"
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.emeland.io/modelsrv/pkg/model/internal/contentequal"
)

type resource interface{ GetResourceId() uuid.UUID }

type leaf struct {
	id   uuid.UUID
	Name string
}

func (l *leaf) GetResourceId() uuid.UUID { return l.id }

type ref struct {
	Obj resource
	ID  uuid.UUID
}

type labels interface {
	GetKeys() iter.Seq[string]
	GetValue(key string) string
}

type kv struct {
	owner *doc // back-pointer, like annotationsData.sink
	m     map[string]string
}

func (k *kv) GetKeys() iter.Seq[string]  { return maps.Keys(k.m) }
func (k *kv) GetValue(key string) string { return k.m[key] }

type doc struct {
	sink   any
	Name   string
	When   *time.Time
	Refs   []*ref
	Tags   []string
	Meta   map[string]string
	Labels labels
	Fn     func()
}

func newDoc() *doc {
	d := &doc{Name: "a", Tags: []string{"x"}, Meta: map[string]string{"k": "v"}}
	d.Labels = &kv{owner: d, m: map[string]string{"l": "1"}}
	return d
}

func TestEqualIgnoresUnexportedFields(t *testing.T) {
	a, b := newDoc(), newDoc()
	a.sink, b.sink = 1, 2
	assert.True(t, contentequal.Equal(a, b))
}

func TestEqualDetectsScalarChange(t *testing.T) {
	a, b := newDoc(), newDoc()
	b.Name = "b"
	assert.False(t, contentequal.Equal(a, b))
}

func TestEqualComparesEmbeddedResourceByID(t *testing.T) {
	id := uuid.New()
	a, b := newDoc(), newDoc()
	a.Refs = []*ref{{Obj: &leaf{id: id, Name: "one"}, ID: id}}
	b.Refs = []*ref{{Obj: &leaf{id: id, Name: "two"}, ID: id}}
	assert.True(t, contentequal.Equal(a, b), "same id, different content of the referenced resource")

	other := uuid.New()
	b.Refs = []*ref{{Obj: &leaf{id: other, Name: "one"}, ID: id}}
	assert.False(t, contentequal.Equal(a, b))
}

func TestEqualResolvedAndIDOnlyRefDiffer(t *testing.T) {
	id := uuid.New()
	a, b := newDoc(), newDoc()
	a.Refs = []*ref{{Obj: &leaf{id: id}, ID: id}}
	b.Refs = []*ref{{ID: id}}
	assert.False(t, contentequal.Equal(a, b))
}

func TestEqualTopLevelResourceComparedByContent(t *testing.T) {
	id := uuid.New()
	assert.False(t, contentequal.Equal(&leaf{id: id, Name: "a"}, &leaf{id: id, Name: "b"}))
	assert.True(t, contentequal.Equal(&leaf{id: id, Name: "a"}, &leaf{id: id, Name: "a"}))
}

func TestEqualTimeByInstant(t *testing.T) {
	now := time.Now()
	inUTC := now.UTC()
	a, b := newDoc(), newDoc()
	a.When, b.When = &now, &inUTC
	assert.True(t, contentequal.Equal(a, b))
}

func TestEqualNilAndEmptyCollectionsAreEqual(t *testing.T) {
	a, b := newDoc(), newDoc()
	a.Tags, b.Tags = nil, []string{}
	a.Meta, b.Meta = nil, map[string]string{}
	assert.True(t, contentequal.Equal(a, b))
}

func TestEqualSliceOrderMatters(t *testing.T) {
	a, b := newDoc(), newDoc()
	a.Tags, b.Tags = []string{"x", "y"}, []string{"y", "x"}
	assert.False(t, contentequal.Equal(a, b))
}

func TestEqualLabelsByKeysAndValues(t *testing.T) {
	a, b := newDoc(), newDoc()
	assert.True(t, contentequal.Equal(a, b), "back-pointer must not be followed")

	b.Labels = &kv{owner: b, m: map[string]string{"l": "2"}}
	assert.False(t, contentequal.Equal(a, b))

	a.Labels = &kv{owner: a, m: map[string]string{"x": ""}}
	b.Labels = &kv{owner: b, m: map[string]string{"y": ""}}
	assert.False(t, contentequal.Equal(a, b), "empty values under different keys")
}

func TestEqualFuncFieldsOnlyEqualWhenNil(t *testing.T) {
	a, b := newDoc(), newDoc()
	assert.True(t, contentequal.Equal(a, b))
	a.Fn, b.Fn = func() {}, func() {}
	assert.False(t, contentequal.Equal(a, b))
}

func TestEqualDifferentTypes(t *testing.T) {
	assert.False(t, contentequal.Equal(newDoc(), &leaf{}))
	assert.True(t, contentequal.Equal(nil, nil))
	assert.False(t, contentequal.Equal(newDoc(), nil))
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./pkg/model/internal/contentequal/...`
Expected: FAIL to build, with `no non-test Go files` or `undefined: contentequal.Equal`.

- [ ] **Step 3: Implement**

```go
// Package contentequal compares model resources by content, to decide
// whether storing a resource again changes anything.
package contentequal

import (
	"iter"
	"reflect"
	"time"

	"github.com/google/uuid"
)

// identified is implemented by every model resource. A resource reached
// through a field (such as the resolved object inside a *Ref) is compared by
// id only: changes to its content are reported by its own events.
type identified interface {
	GetResourceId() uuid.UUID
}

// keyValues is implemented by annotations.Annotations. Annotations hold a
// back-pointer to their owner, so they are compared by keys and values only.
type keyValues interface {
	GetKeys() iter.Seq[string]
	GetValue(key string) string
}

var timeType = reflect.TypeFor[time.Time]()

// Equal reports whether a and b carry the same content. Unexported fields
// (event sink, registration state) are ignored. Nil and empty slices or maps
// are equal; slice order matters. Non-nil func, chan and unsafe-pointer
// values are never equal, so unknown shapes err towards emitting an event.
func Equal(a, b any) bool {
	return equal(reflect.ValueOf(a), reflect.ValueOf(b), true)
}

func equal(a, b reflect.Value, top bool) bool {
	if !a.IsValid() || !b.IsValid() {
		return a.IsValid() == b.IsValid()
	}
	if a.Type() != b.Type() {
		return false
	}
	switch a.Kind() {
	case reflect.Interface, reflect.Pointer:
		return equalIndirect(a, b, top)
	case reflect.Struct:
		return equalStruct(a, b)
	case reflect.Slice:
		if a.Len() != b.Len() {
			return false
		}
		for i := range a.Len() {
			if !equal(a.Index(i), b.Index(i), false) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.Len() != b.Len() {
			return false
		}
		it := a.MapRange()
		for it.Next() {
			bv := b.MapIndex(it.Key())
			if !bv.IsValid() || !equal(it.Value(), bv, false) {
				return false
			}
		}
		return true
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return a.IsNil() && b.IsNil()
	default:
		return a.Equal(b)
	}
}

func equalIndirect(a, b reflect.Value, top bool) bool {
	if a.IsNil() || b.IsNil() {
		return a.IsNil() == b.IsNil()
	}
	if ka, ok := a.Interface().(keyValues); ok {
		kb, ok := b.Interface().(keyValues)
		return ok && equalKeyValues(ka, kb)
	}
	if !top {
		if ia, ok := a.Interface().(identified); ok {
			ib, ok := b.Interface().(identified)
			return ok && ia.GetResourceId() == ib.GetResourceId()
		}
	}
	if a.Kind() == reflect.Pointer && a.Pointer() == b.Pointer() {
		return true
	}
	return equal(a.Elem(), b.Elem(), top)
}

func equalStruct(a, b reflect.Value) bool {
	if a.Type() == timeType {
		return a.Interface().(time.Time).Equal(b.Interface().(time.Time))
	}
	for i := range a.NumField() {
		if !a.Type().Field(i).IsExported() {
			continue
		}
		if !equal(a.Field(i), b.Field(i), false) {
			return false
		}
	}
	return true
}

func equalKeyValues(a, b keyValues) bool {
	bKeys := map[string]struct{}{}
	for k := range b.GetKeys() {
		bKeys[k] = struct{}{}
	}
	n := 0
	for k := range a.GetKeys() {
		if _, ok := bKeys[k]; !ok || a.GetValue(k) != b.GetValue(k) {
			return false
		}
		n++
	}
	return n == len(bKeys)
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./pkg/model/internal/contentequal/...`
Expected: `ok`.

- [ ] **Step 5: Run the full suite and commit**

Run: `make test`
Expected: exit 0.

```bash
git add pkg/model/internal/contentequal
git commit -m "feat(model): add content equality for model resources"
```

### Task 2: `AddFinding` skips the event for unchanged findings

**Files:**
- Modify: `pkg/model/structure.go` (`AddFinding`)
- Test: `pkg/model/finding_noop_update_test.go` (new)
- Modify: `docs/findings.md` (one paragraph)

**Interfaces:**
- Consumes: `contentequal.Equal(a, b any) bool` from Task 1.
- Produces: no API change. `AddFinding` of an unchanged finding returns `nil`, stores and registers the new object, and emits nothing.

- [ ] **Step 1: Write the failing tests**

```go
package model_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.emeland.io/modelsrv/pkg/events"
	"go.emeland.io/modelsrv/pkg/model/common"
	"go.emeland.io/modelsrv/pkg/model/finding"
)

type findingFixture struct {
	id, typeID, subject uuid.UUID
}

func newFindingFixture() findingFixture {
	return findingFixture{id: uuid.New(), typeID: uuid.New(), subject: uuid.New()}
}

func (fx findingFixture) build() finding.Finding {
	f := finding.NewFinding(fx.id)
	f.SetDisplayName("Unknown K8s API resource")
	f.SetDescription("foo.io/v1/widgets is served but not classified")
	f.SetFindingTypeById(fx.typeID)
	f.SetResources([]*common.ResourceRef{{ResourceId: fx.subject, ResourceType: events.ContextResource}})
	f.GetAnnotations().Add("example.emeland.io/key", "foo.io/v1/widgets")
	return f
}

func findingEvents(t *testing.T, sink events.EventSink) []events.Event {
	t.Helper()
	ls, ok := sink.(*events.ListSink)
	require.True(t, ok)
	var out []events.Event
	for _, e := range ls.GetEvents() {
		if e.ResourceType == events.FindingResource {
			out = append(out, e)
		}
	}
	return out
}

func TestAddFindingUnchangedEmitsNoEvent(t *testing.T) {
	m, sink := newStoreModel(t)
	fx := newFindingFixture()

	require.NoError(t, m.AddFinding(fx.build()))
	again := fx.build()
	require.NoError(t, m.AddFinding(again))

	evs := findingEvents(t, sink)
	require.Len(t, evs, 1)
	assert.Equal(t, events.CreateOperation, evs[0].Operation)
	assert.Same(t, again, m.GetFindingById(fx.id), "the new object is stored")
}

func TestAddFindingUnchangedObjectIsRegistered(t *testing.T) {
	m, sink := newStoreModel(t)
	fx := newFindingFixture()
	require.NoError(t, m.AddFinding(fx.build()))
	again := fx.build()
	require.NoError(t, m.AddFinding(again))

	again.SetDescription("changed through the setter")

	evs := findingEvents(t, sink)
	require.Len(t, evs, 2)
	assert.Equal(t, events.UpdateOperation, evs[1].Operation)
}

func TestAddFindingChangedContentEmitsUpdate(t *testing.T) {
	cases := map[string]func(f finding.Finding){
		"description": func(f finding.Finding) { f.SetDescription("other") },
		"annotation":  func(f finding.Finding) { f.GetAnnotations().Add("example.emeland.io/key", "other") },
		"type":        func(f finding.Finding) { f.SetFindingTypeById(uuid.New()) },
		"resources": func(f finding.Finding) {
			r := f.GetResources()
			f.SetResources([]*common.ResourceRef{{ResourceId: uuid.New(), ResourceType: events.NodeResource}, r[0]})
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			m, sink := newStoreModel(t)
			fx := newFindingFixture()
			require.NoError(t, m.AddFinding(fx.build()))
			changed := fx.build()
			mutate(changed)
			require.NoError(t, m.AddFinding(changed))

			evs := findingEvents(t, sink)
			require.Len(t, evs, 2)
			assert.Equal(t, events.UpdateOperation, evs[1].Operation)
		})
	}
}

func TestAddFindingKeepsResourceIndex(t *testing.T) {
	m, _ := newStoreModel(t)
	fx := newFindingFixture()
	require.NoError(t, m.AddFinding(fx.build()))
	require.NoError(t, m.AddFinding(fx.build()))
	assert.Len(t, m.GetFindingsReferencingResource(fx.subject), 1, "after no-op re-add")

	moved := fx
	moved.subject = uuid.New()
	require.NoError(t, m.AddFinding(moved.build()))
	assert.Empty(t, m.GetFindingsReferencingResource(fx.subject))
	assert.Len(t, m.GetFindingsReferencingResource(moved.subject), 1)
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./pkg/model/ -run 'TestAddFinding' -v`
Expected: `TestAddFindingUnchangedEmitsNoEvent` and `TestAddFindingUnchangedObjectIsRegistered` FAIL (two finding events, then three). The other two pass already; they guard behavior that must not change.

- [ ] **Step 3: Implement**

In `pkg/model/structure.go`, add the import `"go.emeland.io/modelsrv/pkg/model/internal/contentequal"` and replace `AddFinding` with:

```go
// AddFinding implements Model. Re-adding a finding whose content is unchanged
// stores and registers the new object but emits no event.
func (m *modelData) AddFinding(f finding.Finding) error {
	op, id, unchanged, err := func() (events.Operation, uuid.UUID, bool, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		id := f.GetFindingId()
		if id == uuid.Nil {
			return events.UnknownOperation, uuid.Nil, false, common.ErrUUIDNotSet
		}
		op := events.CreateOperation
		unchanged := false
		if old, exists := m.findingsByUUID[id]; exists {
			op = events.UpdateOperation
			unchanged = contentequal.Equal(old, f)
			unindexFindingLocked(m, old)
		}
		f.Register(m.sink)
		m.findingsByUUID[id] = f
		indexFindingLocked(m, f)
		return op, id, unchanged, nil
	}()
	if err != nil {
		return err
	}
	if unchanged {
		return nil
	}
	// Do not hold m.mu during sink.Receive: filters call back into Model.
	if err := m.sink.Receive(events.FindingResource, op, id, f); err != nil {
		fmt.Println("Error receiving ", events.FindingResource, "| ", op, " event: ", err)
	}
	return nil
}
```

Call `contentequal.Equal` **before** `f.Register`. The result is the same, because the sink fields are unexported and ignored. Comparing first keeps that independent of the field layout.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./pkg/model/ -run 'TestAddFinding' -v`
Expected: all PASS.

- [ ] **Step 5: Document**

Append this to `docs/findings.md`:

```markdown
### Re-adding an unchanged finding

`Model.AddFinding` with a finding whose ID already exists and whose content
(display name, description, type reference, resources, annotations) is
unchanged stores the new object but emits no event. Producers may therefore
re-add their current findings on every scan without flooding subscribers.
A changed type reference that resolves to the same ID (resolved object vs.
ID only) and a reordered `Resources` list both count as changes.
```

- [ ] **Step 6: Run the full suite and commit**

Run: `make test`
Expected: exit 0. Watch for existing tests that count finding events after identical re-adds. Any such test pinned the old behavior: update its expected count and say so in the commit message.

```bash
git add pkg/model/structure.go pkg/model/finding_noop_update_test.go docs/findings.md
git commit -m "feat(model): emit no event when an unchanged finding is re-added"
```

---

## Phase 2: all resource types (gated on decision D1)

**Do not start Phase 2 until D1 is decided and recorded in an ADR under `docs/adr/`.**

**D1 — Who resolves a finding whose cited resource already exists?** `resolvefindings` only re-checks findings when a Create or Update event arrives for a non-finding resource. Today producers re-add unchanged resources often, and each re-add emits an Update. A finding added *after* its cited resource exists therefore gets resolved by the next redundant event. Phase 2 removes those events. Options:

- **(a) Recommended:** `resolvefindings` also checks a finding's `Resources[1:]` when the finding itself is created or updated, and deletes it at once if all cited resources exist. This changes the comment "Never suppress or rewrite finding ingress" in `resolvefindings.go`, so the maintainers must agree.
- **(b)** Keep Phase 1 only. Non-finding re-adds keep emitting Updates.
- **(c)** Suppress no-op Updates only for resource types that no filter reacts to. This is fragile: every new filter would have to update the list.

### Task 3: pin the current resolution behavior (before any Phase 2 change)

**Files:**
- Test: `pkg/eventfilter/resolvefindings/resolvefindings_test.go` (extend, in the file's existing style)

- [ ] **Step 1: Add the test.** Build a model with the resolve-findings filter chain, the same way the existing tests in that file do. Add Node N. Then add a finding F whose `Resources` are `[subject, {N, NodeResource}]`. Re-add an identical copy of N. Assert that F is gone (`GetFindingById(F) == nil`).
- [ ] **Step 2: Run it.** `go test ./pkg/eventfilter/resolvefindings/ -run <name> -v`. Expected: PASS on current code. If it fails, resolution does not depend on redundant re-adds: record that in the D1 ADR, because D1 then becomes unnecessary.
- [ ] **Step 3: If D1 = (a):** implement finding-ingress resolution in `filterFunc` (`case events.FindingResource`: call `tryResolveDanglingRef`-style logic against the finding's own refs). Then change the Task 3 test so that F is gone **right after F is added**, without re-adding N. Watch it fail before implementing and pass after. Commit.

### Task 4: `addEventEnabled` skips the event for unchanged resources

**Files:**
- Modify: `pkg/model/structure.go` (`addEventEnabled`)
- Test: `pkg/model/noop_update_test.go` (new)

- [ ] **Step 1: Write the failing test.** It is table-driven over `AddNode`, `AddContext`, `AddFindingType` and `AddSystem`. For each, build two identical objects with the same ID, add both, and assert exactly one event of that resource type (`CreateOperation`) and `assert.Same` for the stored object. A second case per type changes `DisplayName` and asserts that the second event is `UpdateOperation`.
- [ ] **Step 2: Run it and confirm it fails:** `go test ./pkg/model/ -run TestAddUnchanged -v`. Expected: FAIL with 2 events instead of 1.
- [ ] **Step 3: Implement:**

```go
		op := events.CreateOperation
		unchanged := false
		if old, exists := store[id]; exists {
			op = events.UpdateOperation
			unchanged = contentequal.Equal(old, obj)
		}
		setRegistered(obj, m.sink)
		store[id] = obj
		return op, id, unchanged, nil
	}()
	if err != nil {
		return err
	}
	if unchanged {
		return nil
	}
```

Change the closure signature to `(events.Operation, uuid.UUID, bool, error)` in the same way as in Task 2.
- [ ] **Step 4: Run `make test`.** Expected: exit 0, including the Task 3 test as rewritten for the D1 decision. The Node CRUD test in `pkg/model/node/node_test.go` re-adds a node with *different* content, so it must still pass unchanged.
- [ ] **Step 5: Commit** `feat(model): emit no event when an unchanged resource is re-added`.

### Task 5: generated setters skip the event when the value is unchanged

**Files:**
- Modify: `tools/gen/type.tmpl` (field setters around lines 76–83, `SetParent` around lines 103–108)
- Regenerate: `make gen`, then `go generate ./...` as `docs/code-generation.md` describes
- Test: `pkg/model/node/node_test.go` (extend)

- [ ] **Step 1: Write the failing test.** Register a Node with a mock sink, call `SetDisplayName("same")` twice, and expect exactly one `Receive` (gomock `.Times(1)`).
- [ ] **Step 2: Run it.** `go test ./pkg/model/node/ -v`. Expected: FAIL, because `Receive` is called twice.
- [ ] **Step 3: Change the template:**

```
func (o *{{$.Name | lower}}Data) Set{{.Name}}(val {{.Type}}) {
	unchanged := contentequal.Equal(o.{{.Name}}, val)
	o.{{.Name}} = val

	if o.isRegistered && !unchanged {
		o.sink.Receive(events.{{$.EventType}}Resource, events.UpdateOperation, o.{{$.IDField}}, o)
	}
}
```

Make the same change in `SetParent`. Add `"go.emeland.io/modelsrv/pkg/model/internal/contentequal"` to the template imports. Then regenerate.
- [ ] **Step 4: Run `make test`.** Expected: exit 0. Existing setter tests set *new* values, so they must still pass. If one sets an identical value and expects an event, it pinned the old behavior: adjust it and name it in the commit.
- [ ] **Step 5: Commit** `feat(gen): setters emit no event for unchanged values`.

---

## Release and follow-up

- Tag a modelsrv release after Phase 1 (minor version, because event behavior changes). Note it in the changelog or release notes: "Re-adding an unchanged finding no longer emits an Update event."
- In `modelsrv-k8s-sensor`: bump `go.emeland.io/modelsrv`. The API-resource reporter's per-scan re-adds then stop producing events with no sensor change. The sensor-side diff (skip `AddFinding` for unchanged resources and unchanged subject) is still worth keeping. It saves work, and it does not depend on the library version.
