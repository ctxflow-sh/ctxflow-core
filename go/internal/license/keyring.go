package license

import "fmt"

// productionSlots are the production keys: the active one and an offline standby. Removing a key needs a new image.
// Both slots ship without a public key. A slot with an empty key is left out of the keyring, so no cert verifies
// against the production keyring until the slots hold the release public keys (a made-up key could be a weak one,
// so no dummy key is used).
var productionSlots = []struct{ alg, kid, publicKey string }{
	{AlgEd25519, "active", ""},
	{AlgEd25519, "standby", ""},
}

// buildKeyring builds a keyring from entries and fails when an entry's kid is not the hash of its key: a wrong
// entry must fail loudly.
func buildKeyring(entries []KeyringEntry) (Keyring, error) {
	keys := make([]KeyringEntry, 0, len(entries))
	for _, e := range entries {
		if e.PublicKey == "" {
			continue
		}
		expected, ok := KidOf(e.PublicKey)
		if !ok || e.Kid != expected {
			return Keyring{}, fmt.Errorf("license keyring: kid %s is not %s", e.Kid, expected)
		}
		keys = append(keys, e)
	}
	return Keyring{RequiredAlgs: []string{AlgEd25519}, Keys: keys}, nil
}

// ActiveKeyring is the keyring the running build trusts. The test build reads CTXFLOW_TEST_PUBLIC_KEYS when it is
// set; any other build has only the production slots.
func ActiveKeyring(getenv func(string) string) (Keyring, error) {
	if entries, ok, err := testKeys(getenv); err != nil {
		return Keyring{}, err
	} else if ok {
		return buildKeyring(entries)
	}
	entries := make([]KeyringEntry, 0, len(productionSlots))
	for _, s := range productionSlots {
		entries = append(entries, KeyringEntry{Alg: s.alg, Kid: s.kid, PublicKey: s.publicKey})
	}
	return buildKeyring(entries)
}
