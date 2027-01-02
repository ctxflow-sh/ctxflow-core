//go:build testbuild

package sso

// plainHTTPIssuer says whether an issuer may be an http URL: the test build reaches a stand-in provider over http.
const plainHTTPIssuer = true
