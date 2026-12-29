package notifications

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
)

// PurgeKind is the periodic kind that deletes the notifications past keeping.
const PurgeKind = "notifications.purge"

// RegisterPurge registers the periodic kind that deletes, across organizations, every expired event, the oldest events
// over the count of their scope and the old receipts of conditions.
// The notifications of an organization, a project, an environment or a user are also deleted with it.
func RegisterPurge(r *runs.Runner) error {
	_, err := runs.RegisterCleanup(r, PurgeKind, purgeEvents)
	return err
}
