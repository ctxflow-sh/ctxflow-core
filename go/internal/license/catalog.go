package license

// FeatureDef is a paid feature: a stable name and the label the UI shows.
type FeatureDef struct {
	Name  string
	Label string
}

// alwaysFree are the surfaces that are free in every plan and can never be gated.
var alwaysFree = []string{"ingest", "data_storage", "gdpr_deletion", "gdpr_export", "two_factor", "email_alerts"}

// IsAlwaysFree is true for a surface that must never be gated.
func IsAlwaysFree(name string) bool {
	for _, free := range alwaysFree {
		if free == name {
			return true
		}
	}
	return false
}

// baseFeatures are the paid features this build ships. A feature is added here by the change that delivers it,
// never before. Names only: the free plan never grants one.
var baseFeatures = []FeatureDef{}

// ActiveFeatures are the paid features this build knows: the shipped ones, and in the test build the test feature.
func ActiveFeatures() []FeatureDef {
	return append(append([]FeatureDef{}, baseFeatures...), testFeatures()...)
}
