//go:build testbuild

package license

// TestFeature is the paid feature that exists only in the test build; the paid route that uses it is in testbuild.
const TestFeature Feature = "ctxflow_test_paid_feature"

// testFeatures is the test feature of the test build.
func testFeatures() []FeatureDef {
	return []FeatureDef{{Name: string(TestFeature), Label: "Test paid feature"}}
}
