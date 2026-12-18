// Package testbuild registers the routes that exist only in the test build.
//
// With `-tags testbuild` Register adds the `/api/_test/*` routes the
// integration suite uses; in a default build Register does nothing and the
// routes are not compiled in. The TS server does the same with
// `CTXFLOW_TEST_BUILD=1` (see nitro.config.ts).
package testbuild

import "context"

// Hooks are what the test routes call into: the modules hand them over, so this package imports none of them.
type Hooks struct {
	// Tasks are the scheduled tasks a test may run now, by name (`purge:sweep`).
	Tasks map[string]func(context.Context) error
	// PurgeIdle returns when no purge sweep kicked by a delete is running or queued.
	PurgeIdle func(context.Context) error
}
