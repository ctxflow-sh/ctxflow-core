//go:build !testbuild

package api

// checkOutput validates nothing in a production build: the handler's output is trusted.
func (a *API) checkOutput(*opContext, any) error { return nil }
