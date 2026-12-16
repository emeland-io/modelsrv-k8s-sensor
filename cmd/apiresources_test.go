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
