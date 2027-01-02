package audit

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// defaultWindow is the window of a read with no `from`.
const defaultWindow = 7 * 24 * time.Hour

// The longest values of the text filters.
const (
	maxIDLength     = 128
	maxTargetLength = 256
)

// targetTypes are the kinds of thing the trail records changes of.
var targetTypes = []string{
	"organization", "member", "invitation", "project", "environment", "api_key", "service_key", "personal_token",
	"alert_rule", "alert_channel", "llm_connection", "model_price", "score_field", "evaluator", "prompt", "erasure",
}

// Filter narrows a read of the trail; a zero field does not narrow. The window is From inclusive, To exclusive.
type Filter struct {
	From, To    time.Time
	ActorID     string
	TargetTypes []string
	Action      string
	ProjectID   string
	// Target matches a target id exactly, or a part of a target label whatever its case.
	Target string
}

// Entry is one change of the trail as it is read.
type Entry struct {
	ID         string
	OccurredAt time.Time
	ActorKind  string
	// ActorID and ActorLabel are nil when the actor has none.
	ActorID, ActorLabel *string
	Action              string
	TargetType          string
	TargetID            string
	TargetLabel         *string
	// ProjectName and EnvironmentName are the current names, nil when there is no project or it is gone.
	ProjectID, ProjectName         *string
	EnvironmentID, EnvironmentName *string
	Changes                        map[string]Change
}

// Change is the values of one field before and after a change; an absent side is not stored.
type Change struct {
	From json.RawMessage `json:"from,omitempty"`
	To   json.RawMessage `json:"to,omitempty"`
}

// window is f with its start filled in: the start of the page cursor, else 7 days before the end (now when open). It is
// VALIDATION on `from` when the start is after the end.
func (f Filter) window(cursorFrom, now time.Time) (Filter, error) {
	end := f.To
	if end.IsZero() {
		end = now
	}
	if f.From.IsZero() {
		f.From = cursorFrom
	}
	if f.From.IsZero() {
		f.From = end.Add(-defaultWindow)
	}
	if f.From.After(end) {
		return f, invalid("from", "`from` must not be after `to`")
	}
	return f, nil
}

func invalid(field, message string) error {
	return apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{field}, Message: message}})
}

// parseFilter reads the filter of a route outside the contract with the checks the contract makes of the list.
func parseFilter(query map[string][]string) (Filter, error) {
	var f Filter
	var issues []apierr.ValidationIssue
	issue := func(field, message string) {
		issues = append(issues, apierr.ValidationIssue{Path: []any{field}, Message: message})
	}
	text := func(field string, limit int) string {
		values, present := query[field]
		switch {
		case !present:
			return ""
		case len(values) > 1:
			issue(field, "expected a single value")
		case values[0] == "" || utf8.RuneCountInString(values[0]) > limit:
			issue(field, "invalid length")
		default:
			return values[0]
		}
		return ""
	}
	instant := func(field string) time.Time {
		value := text(field, maxIDLength)
		if value == "" {
			return time.Time{}
		}
		at, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			issue(field, "expected an RFC 3339 date-time")
		}
		return at
	}
	f.From, f.To = instant("from"), instant("to")
	f.ActorID, f.Action = text("actorId", maxIDLength), text("action", maxIDLength)
	f.ProjectID, f.Target = text("projectId", maxIDLength), text("target", maxTargetLength)
	f.TargetTypes = query["targetType"]
	if slices.ContainsFunc(f.TargetTypes, func(t string) bool { return !slices.Contains(targetTypes, t) }) {
		issue("targetType", "unknown target type")
	}
	if len(issues) > 0 {
		return Filter{}, apierr.NewValidation(issues)
	}
	return f, nil
}

// likePattern is a LIKE pattern that matches text anywhere, its wildcards read as plain characters.
func likePattern(text string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text) + "%"
}

// csvColumns is the header row of the CSV export, in the order of csvCells.
var csvColumns = []string{
	"occurred_at", "actor_kind", "actor_id", "actor_label", "action", "target_type", "target_id", "target_label",
	"project_id", "project_name", "environment_id", "environment_name", "changes",
}

// csvCells are the CSV values of an entry.
func csvCells(e Entry) ([]any, error) {
	changes, err := json.Marshal(e.Changes)
	if err != nil {
		return nil, err
	}
	return []any{
		wire.ISO(e.OccurredAt), e.ActorKind, e.ActorID, e.ActorLabel, e.Action, e.TargetType, e.TargetID, e.TargetLabel,
		e.ProjectID, e.ProjectName, e.EnvironmentID, e.EnvironmentName, string(changes),
	}, nil
}

// exportFilename names the export of the window of f, which ends at now when open.
func exportFilename(f Filter, now time.Time) string {
	end := f.To
	if end.IsZero() {
		end = now
	}
	return "audit-log-" + f.From.UTC().Format(time.DateOnly) + "-" + end.UTC().Format(time.DateOnly) + ".csv"
}
