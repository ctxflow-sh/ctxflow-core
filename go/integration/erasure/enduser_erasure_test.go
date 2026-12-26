//go:build integration

package erasure

import "testing"

// TestEndUserErasure checks the erasure of an end user by user.id: the lifecycle (search, erase, list, late spans, cancel,
// sweep), the keys that name a user, the reads that hide a pending user and who may call it.
func TestEndUserErasure(t *testing.T) {
	f := startEraseSuite(t)
	t.Run("hides at once, cancels, then erases after the grace period and keeps the chain verifiable", f.hideCancelErase)
	t.Run("keeps a shared text content until its last end user is erased", f.sharedContents)
	t.Run("leaves no content of an end user whose erasure takes several steps", f.contentsAcrossSteps)
	t.Run("erases a user named only by enduser.id and one named only on a child span", f.wherever)
	t.Run("counts an agent under a tool under an agent as no turn of its own, and one conversation per trace", f.nestedTurns)
	t.Run("shows a remaining user, never the erased one, and brings the label back on cancel", f.sharedLabel)
	t.Run("keeps the app role from writing the erasure table and the ledger", f.appPrivileges)
	t.Run("walks the life of an erasure and checks response, database and read back at every step", f.lifecycleWalk)
	t.Run("hides every span of the trace at once, also those that arrived before the span that names the user, on the lists and on the detail reads", f.hiddenDetails)
	t.Run("roles, other organization and invalid input", f.access)
}
