// Package testbuild registers the routes that exist only in the test build.
//
// With `-tags testbuild` Register adds the `/api/_test/*` routes the
// integration suite uses; in a default build Register does nothing and the
// routes are not compiled in.
package testbuild

import (
	"context"
	"encoding/json"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
)

// Hooks are what the test routes call into: the modules hand them over, so this package imports none of them.
type Hooks struct {
	// RunJob runs a background job now, by name (`purge:sweep`), and returns what it reported. It returns jobs.ErrUnknown for another name.
	RunJob func(ctx context.Context, name string) (json.RawMessage, error)
	// RunExecution runs an execution of a background kind to its end, without the queue, and returns it as JSON (its final
	// state). An empty tenant is the scope of the instance. It returns runs.ErrUnknownKind for a kind that is not registered.
	RunExecution func(ctx context.Context, kind, tenantID, projectID, environmentID string, input json.RawMessage) (json.RawMessage, error)
	// PurgeIdle returns when no purge sweep kicked by a delete is running or queued.
	PurgeIdle func(context.Context) error
	// CIMDDocument registers the metadata document a client id answers with, in place of a fetch over the network.
	CIMDDocument func(clientID string, document []byte)
	// RevokeConsent revokes a consent of a user, as the connected apps screen does, with any user id.
	RevokeConsent func(ctx context.Context, userID, consentID string) error
	// Entitler gives the entitlements of an organization, for the limit route.
	Entitler Entitler
	// Gate is the license gate of the instance, for the paid routes (enterprise code never builds one).
	Gate license.Gate
	// AlertReads is the readings the evaluator of the alert rules has made since the server started.
	AlertReads func() int64
	// SetTXT sets the TXT records of a DNS name, as TXTSeam gave it.
	SetTXT func(name string, values []string)
}
