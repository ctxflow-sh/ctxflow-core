package evals

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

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
// score may name a trace that has not arrived. VALIDATION and NOT_FOUND name the failed input as `scores[i]`. Entries of
// a trace under a pending erasure, or repeated in the batch, are a *RefusedError: the caller may write the others in
// the same transaction. Otherwise it is called once per writer and transaction: it takes its locks in one order.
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
	values, repeated, err := checkValues(inputs, fields, settings.StoreText)
	if err != nil {
		return Written{}, err
	}
	if err := lockForWrite(ctx, tx, env, w, inputs, repeated); err != nil {
		return Written{}, err
	}
	rows, commentDropped := batchRows(inputs, fields, values, settings.StoreText)
	written, err := writeBatch(ctx, tx, env, w, settings, rows)
	if err != nil {
		return Written{}, err
	}
	out := Written{Scores: make([]ScoreView, len(written)), CommentDropped: commentDropped}
	for i, row := range written {
		out.Scores[i] = viewOf(row, fields[i], settings.TextAfter)
	}
	return out, nameAuthors(ctx, tx, env.TenantID, out.Scores)
}

// viewOf is the score as a reader may see it, with its field.
func viewOf(s Score, f ScoreConfig, textAfter time.Time) ScoreView {
	return ScoreView{Score: visible(s, textAfter), Field: f, TextExpired: textExpired(s, textAfter)}
}

// batchRows is the entries as they are written; true when a comment was dropped because the project stores no text.
func batchRows(inputs []ScoreInput, fields []ScoreConfig, values []scoreValue, storeText bool) ([]batchRow, bool) {
	rows := make([]batchRow, len(inputs))
	dropped := false
	for i, in := range inputs {
		rows[i] = batchRow{
			ID: uuid.NewString(), TraceID: in.TraceID, SpanID: in.SpanID, ItemRef: in.ItemRef,
			ConfigID: fields[i].ID, ValueNum: values[i].number, ValueText: values[i].text,
		}
		switch {
		case in.Comment == "":
		case !storeText:
			dropped = true
		default:
			rows[i].Comment = &in.Comment
		}
	}
	return rows, dropped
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

// lockForWrite locks the writer on the traces of the batch, and refuses the repeated entries and the ones of a trace
// a pending erasure hides.
func lockForWrite(ctx context.Context, tx db.TenantTx, env db.Environment, w Writer, inputs []ScoreInput, repeated []int) error {
	traces := make([]string, len(inputs))
	for i, in := range inputs {
		traces[i] = in.TraceID
	}
	if err := lockTraces(ctx, tx, writerLocks(env.EnvironmentID, w.Source, w.Author, traces)); err != nil {
		return err
	}
	hidden, err := hiddenTraces(ctx, tx, env, traces)
	if err != nil {
		return err
	}
	refused := &RefusedError{Repeated: repeated}
	for i, id := range traces {
		if slices.Contains(hidden, id) {
			refused.Erased = append(refused.Erased, i)
		}
	}
	if len(refused.Erased)+len(refused.Repeated) > 0 {
		return refused
	}
	return nil
}

// checkValues checks each value against its field. It also gives the positions of the entries that write the same
// score as an earlier one.
func checkValues(inputs []ScoreInput, fields []ScoreConfig, storeText bool) ([]scoreValue, []int, error) {
	var issues issueSet
	var repeated []int
	seen := make(map[scoreKey]bool, len(inputs))
	values := make([]scoreValue, len(inputs))
	for i, in := range inputs {
		f := fields[i]
		switch k := (scoreKey{in.Target, f.ID}); {
		case seen[k]:
			repeated = append(repeated, i)
		case f.ArchivedAt != nil:
			issues.add("the field "+f.Name+" is archived", "scores", i, "field")
		case f.ValueType == TypeText && !storeText:
			issues.add(textNotStoredMessage, "scores", i, "field")
		default:
			seen[k] = true
			values[i] = valueOf(&issues, in, f.ValueType, i)
		}
	}
	return values, repeated, issues.err()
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

// DeleteScore removes a current score and the versions it replaced. A person owns the scores they gave; any other
// score, and any delete with a service key, needs the configure permission. It returns the versions removed.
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

// mayDelete reports whether the caller owns the score or may delete any. A score does not record which service key
// wrote it, so a key owns none.
func mayDelete(c tenant.Context, s Score) bool {
	own := c.UserID != "" && s.Source == SourceHuman && s.AuthorKey == c.UserID
	return own || auth.Role(c.Role).Allows(auth.Permissions{"score": {"configure"}})
}

// deleteLocked removes the versions of a score under the lock of its writer; NOT_FOUND when a pending erasure hides the
// trace or another request removed the score first.
func deleteLocked(ctx context.Context, tx db.TenantTx, env db.Environment, s Score) (int64, error) {
	if err := lockTraces(ctx, tx, writerLocks(env.EnvironmentID, s.Source, s.AuthorKey, []string{s.TraceID})); err != nil {
		return 0, err
	}
	hidden, err := hiddenTraces(ctx, tx, env, []string{s.TraceID})
	if err != nil {
		return 0, err
	}
	deleted, err := deleteVersions(ctx, tx, s)
	if err == nil && (len(hidden) > 0 || deleted == 0) {
		return 0, apierr.NewNotFound(scoreNotFoundMessage)
	}
	return deleted, err
}
