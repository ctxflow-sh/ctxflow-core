package harness

import (
	"net/http"
	"testing"
)

// ModelPrice is a price of a project as the API returns it: USD per 1M tokens, as decimal strings.
type ModelPrice struct {
	ID            string  `json:"id"`
	Provider      *string `json:"provider"`
	Model         string  `json:"model"`
	ValidFrom     *string `json:"validFrom"`
	InputUsd      string  `json:"inputUsd"`
	OutputUsd     string  `json:"outputUsd"`
	CacheReadUsd  *string `json:"cacheReadUsd"`
	CacheWriteUsd *string `json:"cacheWriteUsd"`
	CreatedAt     string  `json:"createdAt"`
	UpdatedAt     string  `json:"updatedAt"`
}

// ModelPricesPath is the route of the prices of a project.
func ModelPricesPath(projectID string) string {
	return ProjectsPath + "/" + projectID + "/model-prices"
}

// CreateModelPrice creates a price of the project through the API as cred.
func CreateModelPrice(t testing.TB, s *Server, cred Credential, projectID string, body map[string]any) ModelPrice {
	t.Helper()
	return OKExact[ModelPrice](t, API(t, s, cred, http.MethodPost, ModelPricesPath(projectID), body))
}
