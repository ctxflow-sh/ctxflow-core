package evals

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// BatchOptions say how a batch treats the fields it names.
type BatchOptions struct {
	// UnknownFields, when set, makes an unknown field name create a field that people are not offered, within these
	// limits. When nil an unknown name is NOT_FOUND.
	UnknownFields *limits.Effective
	// CreatedBy is recorded on the fields the write creates.
	CreatedBy string
	// EvaluatorRunID is the run that made judge scores.
	EvaluatorRunID *string
	// WholeComments accepts a comment of any size; the caller bounds it and checks that it can be stored.
	WholeComments bool
}

// FieldLimits returns the limits a write that creates fields must stay within. It is read before the transaction of the
// write.
func (s *Service) FieldLimits(ctx context.Context, tenantID string) (limits.Effective, error) {
	ent, err := s.ent.Entitlements(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return limits.Effective(ent.Limits), nil
}

// WriteEach writes the entries that can be stored, each with its own source and author, in the transaction of the
// caller, and returns the others in order. A field is created only for an entry that is stored. An error means that
// nothing may be committed.
func (s *Service) WriteEach(ctx context.Context, tx db.TenantTx, env db.Environment, o BatchOptions, entries []Entry) ([]Failed, error) {
	var failed []Failed
	var sound []int
	for i, e := range entries {
		var issues issueSet
		checked := e.ScoreInput
		if o.WholeComments {
			checked.Comment = ""
		}
		checkInput(&issues, checked, i)
		checkRef(&issues, e.Author, "scores", i, "author")
		if err := issues.err(); err != nil {
			failed = append(failed, newFailed(i, reasonOf(err)))
			continue
		}
		sound = append(sound, i)
	}
	if len(sound) == 0 {
		return failed, nil
	}
	p, err := planWrite(ctx, tx, env, o, entries, sound)
	if err != nil {
		return nil, err
	}
	var stored []int
	for _, i := range sound {
		switch {
		case slices.Contains(p.erased, i):
			f := newFailed(i, traceNotFoundMessage)
			f.Erased = true
			failed = append(failed, f)
		case slices.Contains(p.repeated, i):
			failed = append(failed, newFailed(i, repeatedMessage))
		case p.errs[i] != nil:
			f := newFailed(i, reasonOf(p.errs[i]))
			if p.fields[i].ArchivedAt != nil {
				f.Summary = archivedSummary
			}
			failed = append(failed, f)
		default:
			stored = append(stored, i)
		}
	}
	slices.SortFunc(failed, func(a, b Failed) int { return a.Index - b.Index })
	if len(stored) == 0 {
		return failed, nil
	}
	_, _, err = p.store(ctx, tx, env, o.EvaluatorRunID, entries, stored)
	return failed, err
}

// targetNames says what a field of each kind scores.
var targetNames = map[string]string{AppliesAnswer: "an answer, not a conversation", AppliesConversation: "a whole conversation, not an answer"}

// writePlan is what a write found out before it writes: the field and value of each entry, and why some entries
// cannot be stored.
type writePlan struct {
	settings ScoringSettingsRow
	// fields, values and errs are by position of the entry.
	fields []ScoreConfig
	values []scoreValue
	errs   []error
	// erased and repeated are the positions of the entries of a hidden trace or author and of the ones that write the
	// same score as an earlier one.
	erased, repeated []int
	// created are the fields to add, each named by at least one entry with no error.
	created []InsertScoreConfigParams
}

// planWrite locks and checks the entries at the positions. It writes nothing. The fields lock, when needed, is taken
// before the writer locks.
func planWrite(ctx context.Context, tx db.TenantTx, env db.Environment, o BatchOptions, entries []Entry, positions []int) (*writePlan, error) {
	if err := tx.InProject(ctx, env.ProjectID); err != nil {
		return nil, err
	}
	settings, err := loadSettings(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return nil, err
	}
	planner, err := newFieldPlanner(ctx, tx, env, o, entries, positions)
	if err != nil {
		return nil, err
	}
	if err := lockAdvisory(ctx, tx, entryLocks(env.EnvironmentID, entries, positions)); err != nil {
		return nil, err
	}
	hidden, missing, err := unwritable(ctx, tx, env, entries, positions)
	if err != nil {
		return nil, err
	}
	authors, err := hiddenAuthors(ctx, tx, env)
	if err != nil {
		return nil, err
	}
	p := &writePlan{
		settings: settings, fields: make([]ScoreConfig, len(entries)), values: make([]scoreValue, len(entries)),
		errs: make([]error, len(entries)),
	}
	seen := make(map[scoreKey]bool, len(positions))
	for _, i := range positions {
		if slices.Contains(hidden, entries[i].TraceID) || slices.Contains(missing, entries[i].ConversationRef) ||
			authors.Hides(entries[i].Source, entries[i].Author) {
			p.erased = append(p.erased, i)
			// Nothing is created for it, so it is not checked against a field either.
			continue
		}
		if err := p.check(planner, seen, entries[i], i); err != nil {
			return nil, err
		}
	}
	p.created = planner.created
	return p, nil
}

// unwritable is, of the entries at the positions, the traces that a pending erasure hides and the refs of the
// conversations that do not exist: an erasure deletes the spans that said they did at once.
func unwritable(ctx context.Context, tx db.TenantTx, env db.Environment, entries []Entry, positions []int) (hidden, missing []string, err error) {
	var traces, refs []string
	for _, i := range positions {
		if ref := entries[i].ConversationRef; ref != "" {
			refs = append(refs, ref)
		} else {
			traces = append(traces, entries[i].TraceID)
		}
	}
	if len(traces) > 0 {
		if hidden, err = hiddenTraces(ctx, tx, env, traces); err != nil {
			return nil, nil, err
		}
	}
	if len(refs) == 0 {
		return hidden, nil, nil
	}
	missing, err = unscorableConversations(ctx, tx, env, refs)
	return hidden, missing, err
}

// unscorableConversations returns the refs among refs of the conversations with no turn to show. It refuses the write
// when a pending erasure holds one of the others.
func unscorableConversations(ctx context.Context, tx db.TenantTx, env db.Environment, refs []string) ([]string, error) {
	if err := holdProject(ctx, tx, env); err != nil {
		return nil, err
	}
	visible, err := visibleRefs(ctx, tx, env, refs)
	if err != nil {
		return nil, err
	}
	held, err := heldConversations(ctx, tx, env)
	if err != nil {
		return nil, err
	}
	// A score of such a conversation would be hidden at once and deleted when the erasure closes.
	if slices.ContainsFunc(visible, func(ref string) bool { return slices.Contains(held, ref) }) {
		return nil, apierr.NewConflict(conversationHeldMessage)
	}
	// Asked after the read above: a step that commits in between is seen here.
	if len(visible) > 0 {
		started, err := erasureStarted(ctx, tx, env)
		if err != nil {
			return nil, err
		}
		if started {
			return nil, apierr.NewConflict(erasureStartedMessage)
		}
	}
	return slices.DeleteFunc(refs, func(ref string) bool { return slices.Contains(visible, ref) }), nil
}

// check resolves the field of the entry at position i and checks its value. A refusal of the entry is kept in the
// plan; the error returned is a failure of the whole write.
func (p *writePlan) check(planner *fieldPlanner, seen map[scoreKey]bool, e Entry, i int) error {
	f, isNew, err := planner.field(e.ScoreInput, i)
	if _, refused := errors.AsType[*apierr.Error](err); refused {
		p.errs[i] = err
		return nil
	}
	if err != nil {
		return err
	}
	p.fields[i] = f
	k := scoreKey{e.Target, f.ID, e.Source, e.Author}
	if seen[k] {
		p.repeated = append(p.repeated, i)
		return nil
	}
	var issues issueSet
	switch {
	case f.AppliesTo != e.appliesTo():
		issues.add("the field "+f.Name+" scores "+targetNames[f.AppliesTo], "scores", i, "field")
	case f.ArchivedAt != nil:
		issues.add("the field "+f.Name+" is archived", "scores", i, "field")
	case f.ValueType == TypeText && !p.settings.StoreText:
		issues.add(textNotStoredMessage, "scores", i, "field")
	default:
		p.values[i] = valueOf(&issues, e.ScoreInput, f.ValueType, i)
	}
	if p.errs[i] = issues.err(); p.errs[i] != nil {
		return nil
	}
	seen[k] = true
	if isNew {
		planner.add(f)
	}
	return nil
}

// err is the refusal of an all-or-nothing write: a missing field or a full project first, then every invalid value,
// then the entries of a hidden trace or author, or repeated.
func (p *writePlan) err(conversation bool) error {
	var issues issueSet
	for _, err := range p.errs {
		if err == nil {
			continue
		}
		domain, ok := errors.AsType[*apierr.Error](err)
		if !ok {
			return err
		}
		data, ok := domain.Data.(apierr.ValidationData)
		if !ok {
			return err
		}
		issues = append(issues, data.Issues...)
	}
	if err := issues.err(); err != nil {
		return err
	}
	if len(p.erased)+len(p.repeated) > 0 {
		return &RefusedError{Erased: p.erased, Repeated: p.repeated, Conversation: conversation}
	}
	return nil
}

// store creates the planned fields and writes the entries at the positions. It returns their current scores, in the
// order of the positions, and whether a comment was dropped because the project stores no text.
func (p *writePlan) store(ctx context.Context, tx db.TenantTx, env db.Environment, evaluatorRunID *string,
	entries []Entry, positions []int,
) ([]Score, bool, error) {
	for _, params := range p.created {
		f, err := insert(ctx, tx, params)
		if err != nil {
			return nil, false, err
		}
		for i := range p.fields {
			if p.fields[i].ID == f.ID {
				p.fields[i] = f
			}
		}
	}
	rows := make([]batchRow, len(positions))
	dropped := false
	for at, i := range positions {
		e := entries[i]
		rows[at] = batchRow{
			ID: uuid.NewString(), TraceID: e.TraceID, SpanID: e.SpanID, ItemRef: e.ItemRef, ConversationRef: e.ConversationRef,
			Source: e.Source, Author: e.Author,
			ConfigID: p.fields[i].ID, ValueNum: p.values[i].number, ValueText: p.values[i].text,
		}
		switch {
		case e.Comment == "":
		case !p.settings.StoreText:
			dropped = true
		default:
			rows[at].Comment = &e.Comment
		}
	}
	written, err := writeBatch(ctx, tx, env, evaluatorRunID, p.settings, rows)
	return written, dropped, err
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

// namesUnknown reports whether the input names, by name, a field the project does not have.
func (x fieldIndex) namesUnknown(in ScoreInput) bool {
	_, ok := x.find(in)
	return !ok && in.FieldID == ""
}

// fieldPlanner gives the field of each input, and plans the unknown names when the writer may create them.
type fieldPlanner struct {
	env     db.Environment
	options BatchOptions
	index   fieldIndex
	now     ScoreConfigTotalsRow
	created []InsertScoreConfigParams
}

func newFieldPlanner(ctx context.Context, tx db.TenantTx, env db.Environment, o BatchOptions, entries []Entry, positions []int) (*fieldPlanner, error) {
	index, err := loadFields(ctx, tx, env.TenantID, env.ProjectID)
	if err != nil {
		return nil, err
	}
	planner := &fieldPlanner{env: env, options: o, index: index}
	unknown := func(i int) bool { return index.namesUnknown(entries[i].ScoreInput) }
	if o.UnknownFields == nil || !slices.ContainsFunc(positions, unknown) {
		return planner, nil
	}
	if planner.now, err = totals(ctx, tx, env.TenantID, env.ProjectID); err != nil {
		return nil, err
	}
	// The fields lock is of the whole project: a full project can create nothing, so it is not taken then.
	full := o.UnknownFields.Check(limits.ScoreFieldsMax, planner.now.Active) != nil
	if !full {
		if err := lockActive(ctx, tx, env.ProjectID); err != nil {
			return nil, err
		}
	}
	// Read again: another writer may have created a name meanwhile.
	if planner.index, err = loadFields(ctx, tx, env.TenantID, env.ProjectID); err != nil || full {
		return planner, err
	}
	planner.now, err = totals(ctx, tx, env.TenantID, env.ProjectID)
	return planner, err
}

// field is the field of the input at position i; isNew when it does not exist yet, to be added once the entry passes.
func (p *fieldPlanner) field(in ScoreInput, i int) (f ScoreConfig, isNew bool, err error) {
	if f, ok := p.index.find(in); ok {
		return f, false, nil
	}
	if p.options.UnknownFields == nil || in.FieldID != "" {
		return ScoreConfig{}, false, apierr.NewNotFound(fieldNotFoundMessage + ": scores[" + strconv.Itoa(i) + "]")
	}
	var issues issueSet
	name, nameErr := names.Trim(in.Field, maxNameLength)
	if nameErr != nil {
		issues.add("expected length <= "+strconv.Itoa(maxNameLength), "scores", i, "field")
	}
	valueType, ok := valueTypeOf(in)
	if !ok {
		issues.add("give exactly one of number, like and text", "scores", i)
	}
	if err := issues.err(); err != nil {
		return ScoreConfig{}, false, err
	}
	planned := int64(len(p.created))
	if err := p.options.UnknownFields.Check(limits.ScoreFieldsMax, p.now.Active+planned); err != nil {
		return ScoreConfig{}, false, err
	}
	return ScoreConfig{ID: uuid.NewString(), Name: name, ValueType: valueType, AppliesTo: in.appliesTo()}, true, nil
}

// add plans the creation of a new field.
func (p *fieldPlanner) add(f ScoreConfig) {
	p.index.byID[f.ID], p.index.byName[f.Name] = f, f
	p.created = append(p.created, InsertScoreConfigParams{
		ID: f.ID, TenantID: p.env.TenantID, ProjectID: p.env.ProjectID, Name: f.Name, ValueType: f.ValueType,
		AppliesTo: f.AppliesTo, Position: p.now.NextPosition + wire.Int32(len(p.created)), Annotatable: false, CreatedBy: &p.options.CreatedBy,
	})
}
