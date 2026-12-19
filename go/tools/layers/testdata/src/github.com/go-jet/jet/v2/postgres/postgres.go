// Package postgres is a stub of the jet dialect package.
package postgres

// Expression is a stub.
type Expression interface{ x() }

// SelectStatement is sealed by an unexported method, like jet's.
type SelectStatement interface {
	Sql() (string, []any)
	sealed()
	AsTable(alias string) Table
	WINDOW(name string) SelectStatement
}

// Insert is a stub.
type Insert interface {
	ON_CONSTRAINT(name string) Insert
}

// INSERT is a stub.
func INSERT() Insert { return nil }

// String binds a parameter.
func String(v string) Expression { return nil }

// Func is a free-text door.
func Func(name string, e ...Expression) Expression { return nil }

// Raw is a free-text door.
func Raw(s string) Expression { return nil }

// StringColumn takes a free identifier.
func StringColumn(name string) Expression { return nil }

type cast struct{}

// CAST is a stub.
func CAST(Expression) *cast { return &cast{} }

// AS inlines its argument.
func (*cast) AS(t string) Expression { return nil }

// AS_BOOL is a typed cast.
func (*cast) AS_BOOL() Expression { return nil }

// SELECT is a stub.
func SELECT() SelectStatement { return nil }

// Table is a stub with an alias.
type Table struct{}

// AS sets an alias.
func (Table) AS(alias string) Table { return Table{} }
