// Package testbuild mounts the routes that exist only in the test build.
//
// With `-tags testbuild` Routes registers the `/api/_test/*` routes the
// integration suite uses; in a default build Routes does nothing and the
// routes are not compiled in. The TS server does the same with
// `CTXFLOW_TEST_BUILD=1` (see nitro.config.ts).
package testbuild
