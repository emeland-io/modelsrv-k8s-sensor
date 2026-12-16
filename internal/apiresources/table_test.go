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
		"apps/v1/deployments",              // no '='
		"apps/v1/deployments=bogus",        // bad label
		"=ignored",                         // bad key
		"cert-manager.io/v1/issuers=known", // known on a non-static-known key
		"apps/*/*=known",                   // known on a wildcard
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
