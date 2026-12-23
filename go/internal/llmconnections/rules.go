// Package llmconnections is the model connections of a project: the provider and the API key of the customer that
// ctxflow calls a language model with. A key is stored sealed and is never returned; its last characters are.
package llmconnections

import (
	"strings"
	"unicode"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/llm"
)

// KeyState says whether the key of a connection can be used.
type KeyState string

// The key states.
const (
	KeySet         KeyState = "set"           // a key is stored and can be opened
	KeyNone        KeyState = "none"          // a compatible server with no key
	KeyNeedsNewKey KeyState = "needs_new_key" // the stored key can no longer be opened: the app secret changed
)

const (
	// maxNameLength is the longest connection name, in characters.
	maxNameLength = 80
	// shownKeyCharacters is how much of the end of a key is stored in clear and shown.
	shownKeyCharacters = 4
	// minKeyToShow keeps the shown characters a small part of the key: a shorter key shows none.
	minKeyToShow = 12
)

// The messages of the errors of the connections.
const (
	projectNotFoundMessage    = "Project not found"
	connectionNotFoundMessage = "Model connection not found"
	nameTakenMessage          = "A connection with this name already exists"
	nothingToChange           = "Nothing to change"
	testLimitMessage          = "Daily limit of connection tests reached for this organization. Try again after 00:00 UTC."
	listLimitMessage          = "Daily limit of model list reads reached for this organization. Try again after 00:00 UTC."

	keyRequired        = "An API key is required for this provider"
	keyAgainRequired   = "Enter the API key again to change the base URL"
	keyHasSpaces       = "The API key may not contain spaces or line breaks"
	baseURLRequired    = "A base URL is required for an OpenAI-compatible server"
	baseURLNotAccepted = "This provider takes no base URL"
	baseURLRefused     = "This address is not allowed: use https and a public address"
	baseURLInvalid     = "Enter an absolute URL without credentials, query or fragment"
)

// The request fields an issue is reported on.
const (
	fieldAPIKey  = "apiKey"
	fieldBaseURL = "baseUrl"
)

// invalid is a VALIDATION error on one field of the request. The value is never part of it.
func invalid(field, message string) *apierr.Error {
	return apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{field}, Message: message}})
}

// cleanKey trims a key and refuses one that cannot go in a header.
func cleanKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if strings.ContainsFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", invalid(fieldAPIKey, keyHasSpaces)
	}
	return key, nil
}

// cleanBaseURL is the stored form of a base URL.
func cleanBaseURL(baseURL string) string {
	return strings.TrimRight(strings.TrimSpace(baseURL), "/")
}

// lastCharacters is what of a key may be shown.
func lastCharacters(key string) string {
	runes := []rune(key)
	if len(runes) < minKeyToShow {
		return ""
	}
	return string(runes[len(runes)-shownKeyCharacters:])
}

// checkShape refuses a base URL or a missing key that the provider does not allow.
func checkShape(provider llm.Provider, baseURL string, hasKey bool) error {
	compatible := provider == llm.OpenAICompatible
	switch {
	case compatible && baseURL == "":
		return invalid(fieldBaseURL, baseURLRequired)
	case !compatible && baseURL != "":
		return invalid(fieldBaseURL, baseURLNotAccepted)
	case !compatible && !hasKey:
		return invalid(fieldAPIKey, keyRequired)
	}
	return nil
}
