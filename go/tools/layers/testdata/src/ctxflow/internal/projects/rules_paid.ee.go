// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package projects

import "ctxflow/internal/platform/db" // want `rules\*\.go is pure: it may not use the database`

var _ db.TenantTx
