package projects

import (
	"ctxflow/internal/platform/db"

	"github.com/go-jet/jet/v2/mysql" // want `only the postgres package of go-jet may be imported`
	pg "github.com/go-jet/jet/v2/postgres"
)

var _ = mysql.Func

func helper(tx db.TenantTx) db.Queryer { return db.Q(tx) }

type evil struct{ pg.SelectStatement } // want `a struct may not embed the jet type SelectStatement`

type row struct{}

func jetAttacks(tx db.TenantTx, alias string) {
	_ = pg.Func("set_config")                 // want `jet Func opens free-text SQL`
	_ = pg.Raw("select 1")                    // want `jet Raw opens free-text SQL`
	_ = pg.StringColumn("a")                  // want `jet StringColumn takes a free identifier`
	_ = pg.CAST(nil).AS("text; drop table x") // want `CAST\(...\).AS inlines its type text`
	_ = pg.CAST(nil).AS_BOOL()
	_ = pg.Table{}.AS("ok_alias")
	_ = pg.Table{}.AS(alias)    // want `AS takes a constant plain identifier`
	_ = pg.Table{}.AS(`a" ; x`) // want `AS takes a constant plain identifier`
	_ = pg.String("bound value")
	_ = pg.SELECT().AsTable("t_ok")
	_ = pg.SELECT().AsTable(alias)            // want `jet AsTable takes a constant plain identifier`
	_ = pg.SELECT().WINDOW(`w AS (); drop x`) // want `jet WINDOW takes a constant plain identifier`
	_ = pg.INSERT().ON_CONSTRAINT(alias)      // want `jet ON_CONSTRAINT takes a constant plain identifier`
	method := pg.SELECT().WINDOW              // want `jet WINDOW takes a string that jet writes unescaped: call it directly`
	_ = method
	_, _ = db.Collect[row](nil, tx, evil{}) // want `must be a jet SelectStatement value`
	_, _ = db.Collect[row](nil, tx, pg.SELECT())
}
