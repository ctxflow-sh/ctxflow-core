package ingest

// Rejection is why a request is refused (HTTP 400). Messages name keys, never values.
type Rejection struct{ Msg string }

func (r *Rejection) Error() string { return r.Msg }

// TooLarge is a request over a size limit (HTTP 413). It is a rejection of its own kind.
type TooLarge struct{ Msg string }

func (t *TooLarge) Error() string { return t.Msg }

func reject(msg string) error { return &Rejection{Msg: msg} }

func tooLarge(msg string) error { return &TooLarge{Msg: msg} }
