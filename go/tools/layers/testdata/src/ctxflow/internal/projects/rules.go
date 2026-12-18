package projects

import (
	"os" // want `rules\*.go is pure: it may not do I/O`

	"ctxflow/internal/platform/db" // want `rules\*.go is pure: it may not use the database`
)

var _ = os.Args
var _ db.TenantTx

func pure() { _ = helper } // want `rules\*.go is pure: it may not use helper \(declared in repo.go\)`
