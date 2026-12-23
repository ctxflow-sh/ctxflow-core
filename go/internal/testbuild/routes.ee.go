// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

//go:build testbuild

package testbuild

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// paidOperationOutput is the answer of the paid operation.
type paidOperationOutput struct {
	Body struct {
		OK bool `json:"ok"`
	}
}

// registerPaidRoute adds the paid routes of the test build: a raw route and a contract operation (enterprise code). The license check is the wrapper's: this
// file never reads the entitlements.
func registerPaidRoute(a *api.API, gate license.Gate) {
	license.FeatureRoute(a, gate, license.TestFeature, http.MethodGet, "/api/_test/paid-feature", guard.OptionalTenant(),
		func(w http.ResponseWriter, _ *http.Request, _ guard.SessionTenant) {
			writeOK(w)
		})
	license.FeatureOperation(a, gate, license.TestFeature, api.Operation{
		ID: "getTestPaidOperation", Method: http.MethodGet, Path: "/_test/paid-operation", Tags: []string{"Test"},
		Summary:  "Paid operation of the test build",
		Audience: api.AudienceInternal, Status: api.StatusDone,
	}, guard.OptionalTenant(), func(context.Context, guard.SessionTenant, *struct{}) (*paidOperationOutput, error) {
		out := &paidOperationOutput{}
		out.Body.OK = true
		return out, nil
	})
}
