package license

// FeatureDef is a paid feature: a stable name and the label the UI shows.
type FeatureDef struct {
	Name  string
	Label string
}

// baseFeatures are the paid features this build ships. A feature is added here by the change that delivers it,
// never before. Names only: the free plan never grants one.
var baseFeatures = []FeatureDef{}

// ActiveFeatures are the paid features this build knows: the shipped ones, and in the test build the test feature.
func ActiveFeatures() []FeatureDef {
	return append(append([]FeatureDef{}, baseFeatures...), testFeatures()...)
}
