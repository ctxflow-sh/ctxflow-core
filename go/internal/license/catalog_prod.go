//go:build !testbuild

package license

// testFeatures has no feature in a production build.
func testFeatures() []FeatureDef { return nil }
