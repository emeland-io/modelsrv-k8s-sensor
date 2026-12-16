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
