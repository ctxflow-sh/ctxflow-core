package ingest

// RejectionError is why a request is refused (HTTP 400). Messages name keys, never values.
type RejectionError struct{ Msg string }

func (r *RejectionError) Error() string { return r.Msg }

// TooLargeError is a request over a size limit (HTTP 413). It is a rejection of its own kind.
type TooLargeError struct{ Msg string }

func (t *TooLargeError) Error() string { return t.Msg }

func reject(msg string) error { return &RejectionError{Msg: msg} }

func tooLarge(msg string) error { return &TooLargeError{Msg: msg} }
