// Package instance holds what the running deployment says about itself.
package instance

import (
	"context"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// SemconvVersion is the version of the ctxflow semantic conventions this build understands.
const SemconvVersion = "0.6.0"

const pingTimeout = 5 * time.Second

// pinger checks that the database answers.
type pinger interface {
	Ping(ctx context.Context) error
}

// HealthBody is the 200 body of getHealth.
type HealthBody struct {
	Status  string `json:"status" enum:"ok"`
	DB      string `json:"db" enum:"ok"`
	Semconv string `json:"semconv"`
}

type healthOutput struct {
	Body HealthBody
}

// Register declares the operations of the instance module on a.
func Register(a *api.API, db pinger) {
	api.Register(a, api.Operation{
		ID:      "getHealth",
		Method:  http.MethodGet,
		Path:    "/health",
		Tags:    []string{"Health"},
		Summary: "Liveness and database reachability",
		Description: "200 while the process and the database answer; 503 with the health report when the database is unreachable. " +
			"Use it for the container healthcheck.",
		Audience: api.AudiencePublic,
		Status:   api.StatusDone,
		Scope:    api.ScopeInstance,
		MCP:      &api.MCP{Expose: false},
		Errors:   []apierr.Code{apierr.Degraded},
	}, guard.None(), health(db))
}

// health answers 200 while the database answers and 503 with the degraded report when it does not.
func health(db pinger) func(context.Context, guard.Anonymous, *struct{}) (*healthOutput, error) {
	return func(ctx context.Context, _ guard.Anonymous, _ *struct{}) (*healthOutput, error) {
		ctx, cancel := context.WithTimeout(ctx, pingTimeout)
		defer cancel()
		if err := db.Ping(ctx); err != nil {
			return nil, apierr.Of(apierr.Degraded, "", apierr.DegradedData{
				Status: "degraded", DB: "unreachable", Semconv: SemconvVersion,
			})
		}
		return &healthOutput{Body: HealthBody{Status: "ok", DB: "ok", Semconv: SemconvVersion}}, nil
	}
}
