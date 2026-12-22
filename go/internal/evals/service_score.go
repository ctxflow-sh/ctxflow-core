package evals

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Writer says who writes a batch of scores, and how.
type Writer struct {
	// Source and Author identify the scorer: a score of the same target, field, source and author replaces the
	// previous one.
	Source, Author string
	// EvaluatorRunID is the run that made judge scores.
	EvaluatorRunID *string
	// UnknownFields, when set, makes an unknown field name create a field that people are not offered, within these
	// limits. When nil an unknown name is NOT_FOUND.
	UnknownFields *limits.Effective
	// CreatedBy is recorded on the fields the write creates.
	CreatedBy string
}

// ScoreView is a score with its field.
type ScoreView struct {
	Score Score
	Field ScoreConfig
	// AuthorName is the name of the person who scored; nil for any other source or a person with no name to show.
	AuthorName *string
	// TextExpired is true when the score had a text or comment that is past the retention of the project.
	TextExpired bool
}

// Written is the outcome of a write: the current score of each input, in order.
type Written struct {
	Scores []ScoreView
	// CommentDropped is true when a comment was not kept because the project stores no text.
	CommentDropped bool
}

// Write writes a batch of scores in the transaction of the caller, all or nothing: the caller rolls back on an error. A
// score equal to the current one (value and comment) writes nothing; any other replaces it and keeps it as history. A
// score may name a trace that has not arrived. VALIDATION and NOT_FOUND name the failed input as `scores[i]`.
// The caller calls it once per transaction: it takes all the locks of the batch in one order.
func (s *Service) Write(ctx context.Context, tx db.TenantTx, env db.Environment, w Writer, inputs []ScoreInput) (Written, error) {
	if err := checkInputs(inputs); err != nil {
		return Written{}, err
	}
	if err := tx.InProject(ctx, env.ProjectID); err != nil {
		return Written{}, err
	}
	settings, err := loadSettings(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return Written{}, err
	}
	fields, err := resolveFields(ctx, tx, env, w, inputs)
	if err != nil {
		return Written{}, err
	}
	values, err := checkValues(inputs, fields, settings.StoreText)
	if err != nil {
		return Written{}, err
	}
	if err := lockForWrite(ctx, tx, env, inputs); err != nil {
		return Written{}, err
	}
	out := Written{Scores: make([]ScoreView, len(inputs))}
	for i, in := range inputs {
		var comment *string
		switch {
		case in.Comment == "":
		case !settings.StoreText:
			out.CommentDropped = true
		default:
			comment = &in.Comment
		}
		row, err := writeOne(ctx, tx, env, w, in.Target, fields[i].ID, values[i], comment, settings)
		if err != nil {
			return Written{}, err
		}
		out.Scores[i] = ScoreView{Score: visible(row, settings.TextAfter), Field: fields[i], TextExpired: textExpired(row, settings.TextAfter)}
	}
	return out, nameAuthors(ctx, tx, env.TenantID, out.Scores)
}

// checkInputs is the checks that need no database: the targets, the comments and how the field is named.
func checkInputs(inputs []ScoreInput) error {
	var issues issueSet
	for i, in := range inputs {
		checkTarget(&issues, in.Target, i)
		checkText(&issues, in.Comment, "scores", i, "comment")
		checkRef(&issues, in.FieldID, "scores", i, "fieldId")
		checkRef(&issues, in.Field, "scores", i, "field")
		if (in.FieldID == "") == (strings.TrimSpace(in.Field) == "") {
			issues.add("name the field with one of fieldId and field", "scores", i, "field")
		}
	}
	return issues.err()
}

// lockForWrite locks the traces of the batch and refuses the ones a pending erasure hides.
func lockForWrite(ctx context.Context, tx db.TenantTx, env db.Environment, inputs []ScoreInput) error {
	traces := make([]string, len(inputs))
	for i, in := range inputs {
		traces[i] = in.TraceID
	}
	if err := lockTraces(ctx, tx, writerLocks(env.EnvironmentID, traces)); err != nil {
		return err
	}
	hidden, err := erasurePending(ctx, tx, env, traces)
	if err == nil && hidden {
		return apierr.NewNotFound(traceNotFoundMessage)
	}
	return err
}

// writeOne makes value and comment the current score of the key, and returns the current row.
func writeOne(ctx context.Context, tx db.TenantTx, env db.Environment, w Writer, t Target, configID string,
	value scoreValue, comment *string, settings ScoringSettingsRow,
) (Score, error) {
	current, found, err := readCurrent(ctx, tx, CurrentScoreParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceID: t.TraceID,
		SpanID: t.SpanID, ItemRef: t.ItemRef, ConfigID: configID, Source: w.Source, AuthorKey: w.Author,
	})
	if err != nil {
		return Score{}, err
	}
	if found {
		if sameContent(visible(current, settings.TextAfter), value, comment) {
			return current, nil
		}
		if err := markSuperseded(ctx, tx, env, current.ID); err != nil {
			return Score{}, err
		}
	}
	return addScore(ctx, tx, InsertScoreParams{
		ID: uuid.NewString(), TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		ConfigID: configID, TraceID: t.TraceID, SpanID: t.SpanID, ItemRef: t.ItemRef, ValueNum: value.number,
		ValueText: value.text, Source: w.Source, AuthorKey: w.Author, EvaluatorRunID: w.EvaluatorRunID, Comment: comment,
	})
}

// checkValues checks each value against its field, and that no two inputs write the same score.
func checkValues(inputs []ScoreInput, fields []ScoreConfig, storeText bool) ([]scoreValue, error) {
	type key struct {
		Target
		configID string
	}
	var issues issueSet
	seen := make(map[key]bool, len(inputs))
	values := make([]scoreValue, len(inputs))
	for i, in := range inputs {
		f := fields[i]
		switch k := (key{in.Target, f.ID}); {
		case seen[k]:
			issues.add("the same field is scored twice for this target", "scores", i)
		case f.ArchivedAt != nil:
			issues.add("the field "+f.Name+" is archived", "scores", i, "field")
		case f.ValueType == TypeText && !storeText:
			issues.add(textNotStoredMessage, "scores", i, "field")
		default:
			seen[k] = true
			values[i] = valueOf(&issues, in, f.ValueType, i)
		}
	}
	return values, issues.err()
}

// fieldIndex is the fields of a project by id and by name.
type fieldIndex struct{ byID, byName map[string]ScoreConfig }

func loadFields(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (fieldIndex, error) {
	rows, err := list(ctx, tx, tenantID, projectID, true)
	if err != nil {
		return fieldIndex{}, err
	}
	index := fieldIndex{byID: make(map[string]ScoreConfig, len(rows)), byName: make(map[string]ScoreConfig, len(rows))}
	for _, f := range rows {
		index.byID[f.ID], index.byName[f.Name] = f, f
	}
	return index, nil
}

func (x fieldIndex) find(in ScoreInput) (ScoreConfig, bool) {
	if in.FieldID != "" {
		f, ok := x.byID[in.FieldID]
		return f, ok
	}
	f, ok := x.byName[strings.TrimSpace(in.Field)]
	return f, ok
}

// resolveFields gives the field of each input, creating the unknown names when the writer may.
func resolveFields(ctx context.Context, tx db.TenantTx, env db.Environment, w Writer, inputs []ScoreInput) ([]ScoreConfig, error) {
	index, err := loadFields(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return nil, err
	}
	// Creating takes the fields lock first and reads again: another writer may have created a name meanwhile.
	if w.UnknownFields != nil && slices.ContainsFunc(inputs, index.namesUnknown) {
		if err := lockActive(ctx, tx, env.ProjectID); err != nil {
			return nil, err
		}
		if index, err = loadFields(ctx, tx, env.TenantID, env.ProjectID); err != nil {
			return nil, err
		}
	}
	out := make([]ScoreConfig, len(inputs))
	for i, in := range inputs {
		if out[i], err = fieldFor(ctx, tx, env, w, index, in, i); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// fieldFor is the field of the input at position i, created and added to the index when the writer may and the name is
// unknown.
func fieldFor(ctx context.Context, tx db.TenantTx, env db.Environment, w Writer, index fieldIndex, in ScoreInput, i int) (ScoreConfig, error) {
	if f, ok := index.find(in); ok {
		return f, nil
	}
	if w.UnknownFields == nil || in.FieldID != "" {
		return ScoreConfig{}, unknownField(i)
	}
	f, err := createHiddenField(ctx, tx, env, w, in, i)
	if err != nil {
		return ScoreConfig{}, err
	}
	index.byID[f.ID], index.byName[f.Name] = f, f
	return f, nil
}

// namesUnknown reports whether the input names, by name, a field the project does not have.
func (x fieldIndex) namesUnknown(in ScoreInput) bool {
	_, ok := x.find(in)
	return !ok && in.FieldID == ""
}

func unknownField(i int) error {
	return apierr.NewNotFound(fieldNotFoundMessage + ": scores[" + strconv.Itoa(i) + "]")
}

// createHiddenField adds the field of an unknown name, with the type of its value. The caller holds the fields lock.
func createHiddenField(ctx context.Context, tx db.TenantTx, env db.Environment, w Writer, in ScoreInput, i int) (ScoreConfig, error) {
	var issues issueSet
	name, err := names.Trim(in.Field, maxNameLength)
	if err != nil {
		issues.add("expected length <= "+strconv.Itoa(maxNameLength), "scores", i, "field")
	}
	valueType, ok := valueTypeOf(in)
	if !ok {
		issues.add("give exactly one of number, like and text", "scores", i)
	}
	if err := issues.err(); err != nil {
		return ScoreConfig{}, err
	}
	position, err := checkRoom(ctx, tx, *w.UnknownFields, env.TenantID, env.ProjectID)
	if err != nil {
		return ScoreConfig{}, err
	}
	return insert(ctx, tx, InsertScoreConfigParams{
		ID: uuid.NewString(), TenantID: env.TenantID, ProjectID: env.ProjectID, Name: name, ValueType: valueType,
		Position: position, Annotatable: false, CreatedBy: &w.CreatedBy,
	})
}

// inEnvironment runs fn in a transaction on an environment of a live project of the caller.
func (s *Service) inEnvironment(ctx context.Context, c tenant.Context, projectID, environmentID string, snapshot bool,
	fn func(context.Context, db.TenantTx, db.Environment) error,
) error {
	if !storable(projectID) || !storable(environmentID) {
		return apierr.NewNotFound(environmentNotFoundMessage)
	}
	return db.WithEnvironment(ctx, s.pool, c.TenantID, c.ProjectID, environmentID, db.EnvironmentOptions{Snapshot: snapshot},
		func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
			if env.ProjectID != projectID {
				return apierr.NewNotFound(environmentNotFoundMessage)
			}
			if err := requireProject(ctx, tx, c.TenantID, projectID); err != nil {
				return err
			}
			return fn(ctx, tx, env)
		})
}

// CreateScores writes the scores a person or a service key gives. A signed-in person (or a personal token) is the
// author of their scores; a service key may name one with author, and creates the field of an unknown name.
func (s *Service) CreateScores(ctx context.Context, c tenant.Context, projectID, environmentID string,
	author *string, inputs []ScoreInput,
) (out Written, err error) {
	w, err := s.writerOf(ctx, c, author)
	if err != nil {
		return Written{}, err
	}
	err = s.inEnvironment(ctx, c, projectID, environmentID, false, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		out, err = s.Write(ctx, tx, env, w, inputs)
		return err
	})
	return out, err
}

// writerOf is the writer of an API call.
func (s *Service) writerOf(ctx context.Context, c tenant.Context, author *string) (Writer, error) {
	var issues issueSet
	if c.UserID != "" {
		if author != nil {
			issues.add("only an API key can name the author", "author")
		}
		return Writer{Source: SourceHuman, Author: c.UserID, CreatedBy: c.AuditRef()}, issues.err()
	}
	w := Writer{Source: SourceAPI, CreatedBy: c.AuditRef()}
	if author != nil {
		w.Author = *author
		checkRef(&issues, w.Author, "author")
	}
	if err := issues.err(); err != nil {
		return Writer{}, err
	}
	ent, err := s.ent.Entitlements(ctx, c.TenantID)
	if err != nil {
		return Writer{}, err
	}
	effective := limits.Effective(ent.Limits)
	w.UnknownFields = &effective
	return w, nil
}

// DeleteScore removes a current score and the versions it replaced. A person owns their own scores and a service key
// the scores given through the API; any other needs the configure permission. It returns the versions removed.
func (s *Service) DeleteScore(ctx context.Context, c tenant.Context, projectID, environmentID, scoreID string) (deleted int64, err error) {
	if !parseScoreID(scoreID) {
		return 0, apierr.NewNotFound(scoreNotFoundMessage)
	}
	err = s.inEnvironment(ctx, c, projectID, environmentID, false, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		score, err := findScore(ctx, tx, env, scoreID)
		if err != nil {
			return err
		}
		if !mayDelete(c, score) {
			return apierr.NewForbidden(notYourScoreMessage)
		}
		deleted, err = deleteLocked(ctx, tx, env, score)
		return err
	})
	return deleted, err
}

// mayDelete reports whether the caller owns the score or may delete any.
func mayDelete(c tenant.Context, s Score) bool {
	own := s.Source == SourceAPI
	if c.UserID != "" {
		own = s.Source == SourceHuman && s.AuthorKey == c.UserID
	}
	return own || auth.Role(c.Role).Allows(auth.Permissions{"score": {"configure"}})
}

// deleteLocked removes the versions of a score under the lock of its trace; NOT_FOUND when a pending erasure hides the
// trace or another request removed the score first.
func deleteLocked(ctx context.Context, tx db.TenantTx, env db.Environment, s Score) (int64, error) {
	if err := lockTraces(ctx, tx, writerLocks(env.EnvironmentID, []string{s.TraceID})); err != nil {
		return 0, err
	}
	hidden, err := erasurePending(ctx, tx, env, []string{s.TraceID})
	if err != nil {
		return 0, err
	}
	deleted, err := deleteVersions(ctx, tx, s)
	if err == nil && (hidden || deleted == 0) {
		return 0, apierr.NewNotFound(scoreNotFoundMessage)
	}
	return deleted, err
}
