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
