package names

import "crypto/sha256"

const needsKnownC6 = 1 // want `taxonomy code "C6"`

type declaredC1 struct { // want `taxonomy code "C1"`
	s4Coverage int // want `taxonomy code "s4"`
}

func s4Unlock() {} // want `taxonomy code "s4"`

func S9() {} // want `taxonomy code "S9"`

func uses(c6Aggregate int) int { // want `taxonomy code "c6"`
	return c6Aggregate
}

func variants() {
	ok, ok2 := 1, 2   // want `numbered variant of "ok"`
	err, err1 := 1, 2 // want `numbered variant of "err"`
	_, _, _, _ = ok, ok2, err, err1
	for kind := range 3 {
		kind2 := kind // want `numbered variant of "kind"`
		_ = kind2
	}
}

// Negative cases: real terms, a digit without its stem, and words that only look like codes.
func clean() {
	sum := sha256.Sum256(nil)
	var base64Text, utf8Len, int64Total, http2Conn, oauth2Token, x509Cert, ipv4Addr, s3Bucket, e2eRun, v1Path, rfc3339Layout string
	_, _, _, _, _, _, _, _, _, _, _, _ = sum, base64Text, utf8Len, int64Total, http2Conn, oauth2Token, x509Cert, ipv4Addr, s3Bucket, e2eRun, v1Path, rfc3339Layout
	lone4 := 1 // no `lone` in the file: not a variant
	scheme := 1
	statement := 2 // "S" and "C" inside a word are not codes
	_, _, _ = lone4, scheme, statement
}
