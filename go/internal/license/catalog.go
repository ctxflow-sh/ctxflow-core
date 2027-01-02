package license

import (
	"fmt"
	"slices"
)

// FeatureDef is a paid feature: a stable name and the label the UI shows.
type FeatureDef struct {
	Name  string
	Label string
}

// FeatureSpansMetered marks an organization whose spans are metered: usage above the quota is billed, so no hard cap
// applies to it.
const FeatureSpansMetered = "spans_metered"

// The audit trail: either feature makes the server record it; FeatureAuditLog is also what lets an organization read it.
const (
	FeatureAuditRecord Feature = "audit_record"
	FeatureAuditLog    Feature = "audit_log"
)

// alwaysFree are the surfaces that are free in every plan and can never be gated.
var alwaysFree = []string{
	"ingest",
	"data_storage",
	"gdpr_deletion",
	"gdpr_export",
	"two_factor",
	"email_alerts",
}

// IsAlwaysFree reports whether name is a surface that must never be gated.
func IsAlwaysFree(name string) bool {
	return slices.Contains(alwaysFree, name)
}

// checkCatalog returns an error when a feature of defs is always free, so it cannot be in the paid catalog.
func checkCatalog(defs []FeatureDef) error {
	for _, def := range defs {
		if IsAlwaysFree(def.Name) {
			return fmt.Errorf("license: %q is always free and cannot be gated", def.Name)
		}
	}
	return nil
}

// baseFeatures are the paid features this build ships. A feature is added here by the change that delivers it,
// never before. Names only: the free plan never grants one.
var baseFeatures = []FeatureDef{
	{Name: FeatureSpansMetered, Label: "Metered span billing"},
	{Name: string(FeatureAuditRecord), Label: "Audit log recording"},
	{Name: string(FeatureAuditLog), Label: "Audit log"},
}

// init stops the process at start when the paid catalog holds an always-free feature.
func init() {
	if err := checkCatalog(ActiveFeatures()); err != nil {
		panic(err)
	}
}

// ActiveFeatures are the paid features this build knows: the shipped ones, and in the test build the test feature.
func ActiveFeatures() []FeatureDef {
	return append(append([]FeatureDef{}, baseFeatures...), testFeatures()...)
}
