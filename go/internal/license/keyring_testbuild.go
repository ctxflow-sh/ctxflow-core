//go:build testbuild

package license

import (
	"encoding/json"
	"fmt"
	"strings"
)

// testKeys reads the keys of a test run: a JSON array of entries in CTXFLOW_TEST_PUBLIC_KEYS.
func testKeys(getenv func(string) string) ([]KeyringEntry, bool, error) {
	raw := strings.TrimSpace(getenv("CTXFLOW_TEST_PUBLIC_KEYS"))
	if raw == "" {
		return nil, false, nil
	}
	var entries []KeyringEntry
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, false, fmt.Errorf("CTXFLOW_TEST_PUBLIC_KEYS: %w", err)
	}
	return entries, true, nil
}
