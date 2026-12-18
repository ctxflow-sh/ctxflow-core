package license

import "fmt"

// FeatureDef is a paid feature: a stable name and the label the UI shows.
type FeatureDef struct {
	Name  string
	Label string
}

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
	for _, free := range alwaysFree {
		if free == name {
			return true
		}
	}
	return false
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
var baseFeatures = []FeatureDef{}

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
