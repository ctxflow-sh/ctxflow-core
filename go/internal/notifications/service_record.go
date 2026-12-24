package notifications

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Notice is one event for the notification centre.
type Notice struct {
	// Kind is an event kind of the catalogue.
	Kind  string
	Scope Scope
	// Severity is that of the catalogue when empty.
	Severity Severity
	// DedupKey joins the repeats: while an event of the same scope, kind and key lives, it counts one more occurrence.
	// Empty makes a row per event.
	DedupKey string
	// Title and Body are English text with no end-user data.
	Title string
	Body  string
	// Link is a path of the web app and ActionLabel the text of its button.
	Link        string
	ActionLabel string
	// Params holds resource ids only.
	Params map[string]string
}

// eventKind is what the catalogue says about an event kind, an error for any other kind.
func eventKind(kind string) (kindSpec, error) {
	spec, ok := catalogue[kind]
	if !ok || spec.Type != TypeEvent {
		return kindSpec{}, fmt.Errorf("%q is not an event kind", kind)
	}
	return spec, nil
}

// Record stores n in the transaction of its producer, so it commits or rolls back with what happened. The transaction
// is one of the organization of n.Scope, or one with no tenant when the scope has none. It returns the id of the event.
func (s *Service) Record(ctx context.Context, tx db.Handle, n Notice) (string, error) {
	spec, err := eventKind(n.Kind)
	if err != nil {
		return "", fmt.Errorf("record notification: %w", err)
	}
	severity := n.Severity
	if severity == "" {
		severity = spec.Severity
	}
	params := []byte("{}")
	if len(n.Params) > 0 {
		if params, err = json.Marshal(n.Params); err != nil {
			return "", fmt.Errorf("record notification: %w", err)
		}
	}
	return storeEvent(ctx, tx, UpsertEventParams{
		ID: uuid.NewString(), TenantID: n.Scope.TenantID, ProjectID: n.Scope.ProjectID, EnvironmentID: n.Scope.EnvironmentID,
		UserID: n.Scope.UserID, Kind: n.Kind, Severity: string(severity), DedupKey: n.DedupKey, Title: n.Title, Body: n.Body,
		Link: n.Link, ActionLabel: n.ActionLabel, Params: params, TtlDays: ttlDays(severity),
	})
}

// Resolve ends the live event of kind, scope and key: it expires some days later.
func (s *Service) Resolve(ctx context.Context, tx db.Handle, kind string, scope Scope, dedupKey string) error {
	if _, err := eventKind(kind); err != nil {
		return fmt.Errorf("resolve notification: %w", err)
	}
	return endEvent(ctx, tx, ResolveEventParams{
		Kind: kind, DedupKey: dedupKey, TenantID: scope.TenantID, ProjectID: scope.ProjectID,
		EnvironmentID: scope.EnvironmentID, UserID: scope.UserID, TtlDays: resolvedDays,
	})
}
