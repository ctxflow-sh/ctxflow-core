package comments

// the reference is server/signals/reader.ts // want `old server`
func a() {}

// This is a port of the reader. // want `old server`
func b() {}

// Same result as the Node server. // want `old server`
func c() {}

// Wraps the text in «quotes». // want `typographic character`
func d() {}

// Says “hello” to the world. // want `typographic character`
func e() {}

// Cursors already issued encode the offset, so the format stays. Rewrites and reports are not ports.
func f() {}

// The server keeps the TypeScript names for stored formats and a report of the run.
func g() {}
