package projects

// Project and Box are domain types used by the cases of the general-utility rule.
type Project struct{}

type Box[T any] struct{ v T }
