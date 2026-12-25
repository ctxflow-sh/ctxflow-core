package llmconnections

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/llm"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ConnectionBody is a model connection. It never holds the key.
type ConnectionBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Provider is "openai", "anthropic", "openai_compatible" or "anthropic_compatible". It never changes.
	Provider string `json:"provider" enum:"openai,anthropic,openai_compatible,anthropic_compatible"`
	// BaseURL is the URL of a compatible server; empty for the other providers.
	BaseURL string `json:"baseUrl"`
	// KeyState is "set", "none" (a compatible server with no key) or "needs_new_key" (the stored key can no longer be
	// opened and has to be entered again).
	KeyState string `json:"keyState" enum:"set,none,needs_new_key"`
	// KeyLast4 is the last four characters of the key; empty for a short key or none.
	KeyLast4  string `json:"keyLast4"`
	CreatedAt string `json:"createdAt" format:"date-time"`
	// LastUsedAt is when a model was last called with the connection; null before the first time.
	LastUsedAt *string `json:"lastUsedAt" format:"date-time" nullable:"true"`
}

func toBody(c Connection) ConnectionBody {
	return ConnectionBody{
		ID: c.ID, Name: c.Name, Provider: string(c.Provider), BaseURL: c.BaseURL, KeyState: string(c.KeyState),
		KeyLast4: c.KeyLast4, CreatedAt: wire.ISO(c.CreatedAt), LastUsedAt: wire.ISOPtr(c.LastUsedAt),
	}
}

// NewConnectionBody is the body of the create route.
type NewConnectionBody struct {
	Name     string `json:"name" doc:"Name of the connection, unique in the project, 1 to 80 characters after trimming."`
	Provider string `json:"provider" enum:"openai,anthropic,openai_compatible,anthropic_compatible" doc:"Kind of API the connection calls; it cannot be changed."`
	BaseURL  string `json:"baseUrl,omitempty" maxLength:"2048" doc:"URL of the server with its version path, such as https://models.example.com/v1; required for the compatible providers, refused for the others."`
	APIKey   string `json:"apiKey,omitempty" maxLength:"2048" writeOnly:"true" doc:"Key of the provider, required for openai and anthropic; stored encrypted and never returned."`
}

// ConnectionPatchBody is the body of the update route: at least one field. The provider cannot be changed.
type ConnectionPatchBody struct {
	Name    *string `json:"name,omitempty" doc:"New name of the connection, 1 to 80 characters after trimming."`
	BaseURL *string `json:"baseUrl,omitempty" maxLength:"2048" doc:"New URL of a compatible server; send apiKey with it."`
	APIKey  *string `json:"apiKey,omitempty" maxLength:"2048" writeOnly:"true" doc:"New key; empty removes the key of a compatible server."`
}

// TestBody is the result of a connection test.
type TestBody struct {
	OK bool `json:"ok"`
	// Failure says why the test failed; null when it passed.
	Failure *string `json:"failure" enum:"needs_new_key,key_rejected,rate_limited,timeout,refused_address,unavailable,rejected" nullable:"true"`
}

// ModelBody is one model that the provider of a connection lists.
type ModelBody struct {
	// ID is the name a run takes.
	ID string `json:"id"`
	// Name is the display name; null when the provider gives none.
	Name *string `json:"name" nullable:"true"`
}

// ModelsBody is the models of a connection.
type ModelsBody struct {
	// Models are in the order of the provider; empty when the read failed.
	Models []ModelBody `json:"models" nullable:"false"`
	// Truncated says that the provider has more models than are listed here.
	Truncated bool `json:"truncated"`
	// Failure says why the models could not be read; null when they were.
	Failure *string `json:"failure" enum:"needs_new_key,key_rejected,rate_limited,timeout,refused_address,unavailable,rejected" nullable:"true"`
}

func toModels(list ModelList) ModelsBody {
	return ModelsBody{Truncated: list.Truncated, Models: slicesx.Map(list.Models, toModel), Failure: failureText(list.Failure)}
}

// failureText is a failure as a body holds it: null when there is none.
func failureText(f Failure) *string {
	if f == FailureNone {
		return nil
	}
	text := string(f)
	return &text
}

func toModel(m llm.Model) ModelBody {
	body := ModelBody{ID: m.ID}
	if m.Name != "" {
		body.Name = &m.Name
	}
	return body
}

type (
	listInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
	}
	createInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      NewConnectionBody
	}
	connectionPath struct {
		ProjectID    string `path:"projectId" minLength:"1"`
		ConnectionID string `path:"connectionId" minLength:"1" doc:"The connection: an id from listLlmConnections."`
	}
	updateInput struct {
		ProjectID    string `path:"projectId" minLength:"1"`
		ConnectionID string `path:"connectionId" minLength:"1" doc:"The connection: an id from listLlmConnections."`
		Body         ConnectionPatchBody
	}
	listOutput       struct{ Body []ConnectionBody }
	connectionOutput struct{ Body ConnectionBody }
	testOutput       struct{ Body TestBody }
	modelsOutput     struct{ Body ModelsBody }
	emptyOutput      struct{}
)

// answer is the response with one connection, or the failure of the use case.
func answer(c Connection, err error) (*connectionOutput, error) {
	if err != nil {
		return nil, err
	}
	return &connectionOutput{Body: toBody(c)}, nil
}

const (
	connectionsPath = "/projects/{projectId}/llm-connections"
	connectionPathT = connectionsPath + "/{connectionId}"
	resource        = "llmConnection"
)

func operation(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: path, Tags: []string{"Model connections"}, Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false}, Errors: errs,
	}
}

// Register declares the operations of the model connections on a.
func Register(a *api.API, s *Service) {
	registerRead(a, s)
	registerChanges(a, s)
	registerUse(a, s)
	registerModels(a, s)
}

func registerRead(a *api.API, s *Service) {
	api.Register(a, operation("listLlmConnections", http.MethodGet, connectionsPath, "Model connections of a project",
		"Oldest first. A key is never returned.", apierr.NotFound).
		Columns("id", "name", "provider", "baseUrl", "keyLast4", "keyState", "lastUsedAt"),
		guard.Can(resource, "read"), func(ctx context.Context, t guard.Tenant, in *listInput) (*listOutput, error) {
			rows, err := s.List(ctx, tenant.From(t), in.ProjectID)
			if err != nil {
				return nil, err
			}
			return &listOutput{Body: slicesx.Map(rows, toBody)}, nil
		})
}

func registerChanges(a *api.API, s *Service) {
	api.Register(a, operation("createLlmConnection", http.MethodPost, connectionsPath, "Add a model connection",
		"409 `CONFLICT` when the name is in use. Owner and admin.", apierr.NotFound, apierr.Conflict),
		guard.Can(resource, "configure"), func(ctx context.Context, t guard.Tenant, in *createInput) (*connectionOutput, error) {
			return answer(s.Create(ctx, tenant.From(t), in.ProjectID, NewConnection{
				Name: in.Body.Name, Provider: llm.Provider(in.Body.Provider), BaseURL: in.Body.BaseURL, APIKey: in.Body.APIKey,
			}))
		})
	api.Register(a, operation("updateLlmConnection", http.MethodPatch, connectionPathT, "Change a model connection",
		"Name, base URL and key. A new base URL needs the key in the same request. Owner and admin.", apierr.NotFound, apierr.Conflict),
		guard.Can(resource, "configure"), func(ctx context.Context, t guard.Tenant, in *updateInput) (*connectionOutput, error) {
			return answer(s.Update(ctx, tenant.From(t), in.ProjectID, in.ConnectionID,
				Patch{Name: in.Body.Name, BaseURL: in.Body.BaseURL, APIKey: in.Body.APIKey}))
		})
}

// registerUse declares the delete and the test of a connection.
func registerUse(a *api.API, s *Service) {
	remove := operation("deleteLlmConnection", http.MethodDelete, connectionPathT, "Delete a model connection",
		"The key is deleted with it. Owner and admin.", apierr.NotFound)
	remove.SuccessStatus = http.StatusNoContent
	remove.Destructive = true
	api.Register(a, remove, guard.Can(resource, "configure"), func(ctx context.Context, t guard.Tenant, in *connectionPath) (*emptyOutput, error) {
		if err := s.Delete(ctx, tenant.From(t), in.ProjectID, in.ConnectionID); err != nil {
			return nil, err
		}
		return &emptyOutput{}, nil
	})
	api.Register(a, operation("testLlmConnection", http.MethodPost, connectionPathT+"/test", "Test a model connection",
		"Asks the provider for its models, which costs no tokens. A failed test is a 200 with `ok` false; 429 `RATE_LIMITED` "+
			"at `model_tests.per_day`. Owner and admin.", apierr.NotFound, apierr.RateLimited),
		guard.Can(resource, "configure"), func(ctx context.Context, t guard.Tenant, in *connectionPath) (*testOutput, error) {
			failure, err := s.Test(ctx, tenant.From(t), in.ProjectID, in.ConnectionID)
			if err != nil {
				return nil, err
			}
			return &testOutput{Body: TestBody{OK: failure == FailureNone, Failure: failureText(failure)}}, nil
		})
}

// answerModels is the response with the models of a connection, or the failure of the use case.
func answerModels(list ModelList, err error) (*modelsOutput, error) {
	if err != nil {
		return nil, err
	}
	return &modelsOutput{Body: toModels(list)}, nil
}

// registerModels declares the list of models of a connection, for those who can launch a judge run.
func registerModels(a *api.API, s *Service) {
	api.Register(a, operation("listLlmConnectionModels", http.MethodGet, connectionPathT+"/models", "Models of a connection",
		"The models the provider lists, asked now. A failed read is a 200 with `failure`; 429 `RATE_LIMITED` at "+
			"`model_lists.per_day`. Those who can launch a run.", apierr.NotFound, apierr.RateLimited),
		guard.Can("evaluator", "run"), func(ctx context.Context, t guard.Tenant, in *connectionPath) (*modelsOutput, error) {
			return answerModels(s.Models(ctx, tenant.From(t), in.ProjectID, in.ConnectionID))
		})
}
