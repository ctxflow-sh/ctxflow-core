// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package projects

import "ctxflow/internal/platform/db"

// An enterprise repo file is a repo file: it may use the database.
func paidRows(tx db.TenantTx) db.Queryer { return db.Q(tx) }
