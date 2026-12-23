package evals

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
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
	// Turn is set in a list of scores whose trace has arrived.
	Turn scoring.TraceTurn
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
// a trace or an author under a pending erasure, or repeated in the batch, are a *RefusedError: the caller may write the others in
// the same transaction. Otherwise it is called once per transaction: it takes its locks in one order. WriteEach stores
// the good entries of a batch in one call.
func (s *Service) Write(ctx context.Context, tx db.TenantTx, env db.Environment, w Writer, inputs []ScoreInput) (Written, error) {
	if err := checkInputs(inputs); err != nil {
		return Written{}, err
	}
	entries := make([]Entry, len(inputs))
	all := make([]int, len(inputs))
	for i, in := range inputs {
		entries[i], all[i] = Entry{ScoreInput: in, Source: w.Source, Author: w.Author}, i
	}
	p, err := planWrite(ctx, tx, env, BatchOptions{UnknownFields: w.UnknownFields, CreatedBy: w.CreatedBy}, entries, all)
	if err != nil {
		return Written{}, err
	}
	if err := p.err(slices.ContainsFunc(inputs, func(in ScoreInput) bool { return in.ConversationRef != "" })); err != nil {
		return Written{}, err
	}
	written, commentDropped, err := p.store(ctx, tx, env, w.EvaluatorRunID, entries, all)
	if err != nil {
		return Written{}, err
	}
	out := Written{Scores: make([]ScoreView, len(written)), CommentDropped: commentDropped}
	for i, row := range written {
		out.Scores[i] = viewOf(row, p.fields[i], p.settings.TextAfter)
	}
	return out, nameAuthors(ctx, tx, env.TenantID, out.Scores)
}

// viewOf is the score as a reader may see it, with its field.
func viewOf(s Score, f ScoreConfig, textAfter time.Time) ScoreView {
	return ScoreView{Score: visible(s, textAfter), Field: f, TextExpired: textExpired(s, textAfter)}
}

// checkInputs is the checks that need no database: the targets, the comments and how the field is named.
func checkInputs(inputs []ScoreInput) error {
	var issues issueSet
	for i, in := range inputs {
		checkInput(&issues, in, i)
	}
	return issues.err()
}

func checkInput(issues *issueSet, in ScoreInput, i int) {
	checkTarget(issues, in.Target, i)
	checkText(issues, in.Comment, "scores", i, "comment")
	checkRef(issues, in.FieldID, "scores", i, "fieldId")
	checkRef(issues, in.Field, "scores", i, "field")
	if (in.FieldID == "") == (strings.TrimSpace(in.Field) == "") {
		issues.add("name the field with one of fieldId and field", "scores", i, "field")
	}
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
	if !parseUUID(scoreID) {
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
	target := targetOf(s)
	if err := lockAdvisory(ctx, tx, writerLocks(env.EnvironmentID, s.Source, s.AuthorKey, []string{target.lockID()})); err != nil {
		return 0, err
	}
	authors, err := hiddenAuthors(ctx, tx, env)
	if err != nil {
		return 0, err
	}
	hidden, err := hiddenTarget(ctx, tx, env, target, len(authors) > 0)
	if err != nil {
		return 0, err
	}
	gone := hidden || authors.Hides(s.Source, s.AuthorKey)
	deleted, err := deleteVersions(ctx, tx, s)
	if err == nil && (gone || deleted == 0) {
		return 0, apierr.NewNotFound(scoreNotFoundMessage)
	}
	return deleted, err
}

// hiddenTarget reports whether a pending erasure hides the target: its trace, or the last turns of its conversation.
func hiddenTarget(ctx context.Context, tx db.TenantTx, env db.Environment, t Target, erasurePending bool) (bool, error) {
	if t.ConversationRef == "" {
		hidden, err := hiddenTraces(ctx, tx, env, []string{t.TraceID})
		return len(hidden) > 0, err
	}
	// With no pending erasure in the project nothing is hidden.
	if !erasurePending {
		return false, nil
	}
	visible, err := visibleRefs(ctx, tx, env, []string{t.ConversationRef})
	return len(visible) == 0, err
}
