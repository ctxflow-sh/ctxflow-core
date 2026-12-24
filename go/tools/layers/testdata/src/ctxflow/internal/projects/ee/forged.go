// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package ee

// A reader forged in enterprise code is refused at its declaration.

type forged[E any] struct{}

func (f forged[E]) Entitlements(tenant string) (E, error) { // want `enterprise code does not read entitlements \(Entitlements\)`
	var zero E
	return zero, nil
}

type flagged struct{}

func (flagged) HasFeature(name string) bool { return true } // want `enterprise code does not read entitlements \(HasFeature\)`

type limited struct{}

func (limited) Limits() map[string]int { return nil } // want `enterprise code does not read entitlements \(Limits\)`

type reader interface {
	Entitlements(tenant string) error // want `enterprise code does not read entitlements \(Entitlements\)`
}
