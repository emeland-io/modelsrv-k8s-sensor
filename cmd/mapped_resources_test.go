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
