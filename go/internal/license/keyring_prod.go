//go:build !testbuild

package license

// testKeys is empty in a production build: the branch that reads test keys does not exist.
func testKeys(func(string) string) ([]KeyringEntry, bool, error) { return nil, false, nil }
