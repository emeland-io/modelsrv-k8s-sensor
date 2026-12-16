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
