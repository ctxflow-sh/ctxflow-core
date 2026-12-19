package harness

import "testing"

// WorldSnapshot is the state of both organizations of a World, to check that a refused request changed nothing in
// either.
type WorldSnapshot [2]TenantSnapshot

// SnapshotWorld snapshots organizations A and B of w.
func SnapshotWorld(t testing.TB, w *World) WorldSnapshot {
	t.Helper()
	return WorldSnapshot{SnapshotTenant(t, w.A.Tenant.TenantID), SnapshotTenant(t, w.B.Tenant.TenantID)}
}

// AssertUnchanged fails the test when a row of either organization of w differs from before.
func (s WorldSnapshot) AssertUnchanged(t testing.TB, w *World) {
	t.Helper()
	AssertUnchanged(t, w.A.Tenant.TenantID, s[0])
	AssertUnchanged(t, w.B.Tenant.TenantID, s[1])
}
