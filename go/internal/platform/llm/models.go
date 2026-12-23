package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// The bounds of a list of models.
const (
	// maxModelPages is the most pages read from a provider.
	maxModelPages = 10
	// maxModels is the most models returned.
	maxModels = 2000
	// maxModelText is the longest identifier and display name kept, in bytes.
	maxModelText = 200
	// anthropicPageSize is the largest page Anthropic gives.
	anthropicPageSize = 1000
)

// Model is one model that a provider lists.
type Model struct {
	ID string
	// Name is the display name; empty when the provider gives none.
	Name string
}

// modelPage is one page of GET /models. A list that is not paged has only data. The paging fields are read as they
// come, so that a server that writes them in another way still passes the connection test.
type modelPage struct {
	Data    []json.RawMessage `json:"data"`
	HasMore json.RawMessage   `json:"has_more"`
	LastID  json.RawMessage   `json:"last_id"`
}

// more reports whether the page says that another one follows.
func (p modelPage) more() bool {
	value := string(p.HasMore)
	return value == "true" || value == "1"
}

// listedModel is one entry of a page: Anthropic names it with display_name, some compatible servers with name.
type listedModel struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Name        string `json:"name"`
}

// Models returns the models the provider lists, in its order. truncated says that the provider has more than were
// read, also because a later page failed. The deadline is the one of ctx, for all pages together, or five minutes when
// it has none.
func (c *Client) Models(ctx context.Context) (models []Model, truncated bool, err error) {
	ctx, cancel := withDeadline(ctx)
	defer cancel()
	list := modelList{seen: map[string]bool{}}
	cursor := ""
	for range maxModelPages {
		page, err := c.modelPage(ctx, c.modelsQuery(cursor))
		if err != nil {
			return list.afterFailure(err)
		}
		if !list.add(page.Data) {
			return list.models, true, nil
		}
		if !page.more() {
			return list.models, false, nil
		}
		next := page.cursor()
		if next == "" || next == cursor {
			break
		}
		cursor = next
	}
	return list.models, true, nil
}

// modelList is the models read so far, each one once.
type modelList struct {
	models []Model
	seen   map[string]bool
}

// afterFailure is the answer when a page could not be read: the models read before it, as a list that was cut, or err
// when there is none or the caller gave up.
func (l *modelList) afterFailure(err error) ([]Model, bool, error) {
	if len(l.models) == 0 || errors.Is(err, context.Canceled) {
		return nil, false, err
	}
	return l.models, true, nil
}

// add takes the models of a page; false when the list is full and one had to be left out.
func (l *modelList) add(data []json.RawMessage) bool {
	for _, raw := range data {
		model, ok := parseModel(raw)
		if !ok || l.seen[model.ID] {
			continue
		}
		if len(l.models) == maxModels {
			return false
		}
		l.seen[model.ID] = true
		l.models = append(l.models, model)
	}
	return true
}

// modelsQuery asks for the page after cursor, in the way of the provider. The first page of an OpenAI API has no
// parameter: a compatible server may refuse one it does not know.
func (c *Client) modelsQuery(cursor string) string {
	query := url.Values{}
	after := "after"
	if c.provider.messagesAPI() {
		query.Set("limit", strconv.Itoa(anthropicPageSize))
		after = "after_id"
	}
	if cursor != "" {
		query.Set(after, cursor)
	}
	if len(query) == 0 {
		return ""
	}
	return "?" + query.Encode()
}

// cursor is what names the next page: last_id, or else the identifier of the last entry.
func (p modelPage) cursor() string {
	var text string
	var number json.Number
	switch {
	case json.Unmarshal(p.LastID, &text) == nil && text != "":
		return text
	case json.Unmarshal(p.LastID, &number) == nil && number != "":
		return number.String()
	case len(p.Data) == 0:
		return ""
	}
	last, _ := parseModel(p.Data[len(p.Data)-1])
	return last.ID
}

// parseModel reads one entry of a page; false for one with no usable identifier.
func parseModel(raw json.RawMessage) (Model, bool) {
	var entry listedModel
	// A field of an unexpected type is left empty; the other fields are still read.
	_ = json.Unmarshal(raw, &entry)
	if !usable(entry.ID) {
		return Model{}, false
	}
	name := entry.DisplayName
	if name == "" {
		name = entry.Name
	}
	if name == entry.ID || !usable(name) {
		name = ""
	}
	return Model{ID: entry.ID, Name: name}, true
}

// usable reports whether an identifier or a name can be shown: not blank, not too long, with no control character.
func usable(text string) bool {
	return strings.TrimSpace(text) != "" && len(text) <= maxModelText && !strings.ContainsFunc(text, unicode.IsControl)
}

// modelPage reads one page of the list of models.
func (c *Client) modelPage(ctx context.Context, query string) (modelPage, error) {
	var page modelPage
	err := c.send(ctx, http.MethodGet, "/models"+query, nil, &page)
	var failed *Error
	// A 404 here is a wrong base URL, not a model.
	if errors.As(err, &failed) && failed.Kind == ErrModelNotFound {
		failed.Kind = ErrUnavailable
	}
	if err == nil && page.Data == nil {
		err = &Error{Kind: ErrUnavailable, Status: http.StatusOK}
	}
	return page, err
}
