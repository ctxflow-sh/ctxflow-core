package evals

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/textx"
)

// The messages of the errors of the evaluators.
const (
	evaluatorNotFoundMessage  = "Evaluator not found"
	evaluatorNameTakenMessage = "An evaluator with this name already exists"
	judgeFieldMessage         = "an evaluator fills an active number or like field"
	modelNameMessage          = "expected a model name of 1 to 200 characters"
	noDefaultConnection       = "choose a connection for the model"
)

// The sources of a prompt.
const (
	promptBuiltIn = "ctxflow"
	promptProject = "project"
)

// PromptVersion is one stored text of the prompt of an evaluator.
type PromptVersion struct {
	ID           string
	Version      int
	Instructions string
	// CreatedBy is nil for a built-in text.
	CreatedBy *string
	CreatedAt time.Time
}

func versionOf(v EvaluatorVersion) PromptVersion {
	return PromptVersion{ID: v.ID, Version: int(v.Version), Instructions: v.Instructions, CreatedBy: v.CreatedBy, CreatedAt: v.CreatedAt}
}

// EvaluatorView is an evaluator with its field and the prompt it uses now.
type EvaluatorView struct {
	ID, Name string
	BuiltIn  bool
	// FieldID is "" while the field of a built-in evaluator has not been created: it is at its first run.
	FieldID, FieldName, FieldDescription, FieldType string
	FieldArchived                                   bool
	// Instructions is the text in use; Version is nil while it is the built-in one.
	Instructions string
	Version      *PromptVersion
	// Default is what a run of the evaluator is offered.
	Default DefaultModel
}

// DefaultModel is the connection and the model of an evaluator. Both are nil when none was set; a model with a nil
// connection is a default whose connection was deleted, and it is not used.
type DefaultModel struct{ ConnectionID, Model *string }

// builtIn gives the field and name facts of a built-in evaluator whose field does not exist yet.
func builtIn(name string) (fieldType, description string) {
	for _, e := range builtInEvaluators {
		if e.name == name {
			return e.fieldType, e.fieldDescription
		}
	}
	return "", ""
}

func evaluatorView(r ListEvaluatorsRow) EvaluatorView {
	v := EvaluatorView{
		ID: r.ID, Name: r.Name, BuiltIn: internalPrompt(r.Name) != "", Instructions: internalPrompt(r.Name),
		Default: DefaultModel{ConnectionID: r.DefaultConnectionID, Model: r.DefaultModel},
	}
	if r.ConfigID != nil && r.FieldName != nil && r.ValueType != nil && r.FieldDescription != nil {
		v.FieldID, v.FieldName, v.FieldType, v.FieldDescription = *r.ConfigID, *r.FieldName, *r.ValueType, *r.FieldDescription
		v.FieldArchived = r.FieldArchivedAt != nil
	} else {
		v.FieldName = r.Name
		v.FieldType, v.FieldDescription = builtIn(r.Name)
	}
	if r.VersionID != nil && r.Version != nil && r.Instructions != nil && r.VersionCreatedAt != nil {
		v.Instructions = *r.Instructions
		v.Version = &PromptVersion{
			ID: *r.VersionID, Version: int(*r.Version), Instructions: *r.Instructions, CreatedBy: r.VersionCreatedBy,
			CreatedAt: *r.VersionCreatedAt,
		}
	}
	return v
}

func (v EvaluatorView) field() fieldOf {
	return fieldOf{name: v.FieldName, description: v.FieldDescription, valueType: v.FieldType}
}

func createBuiltInEvaluators(ctx context.Context, tx db.TenantTx, tenantID, projectID string, fieldIDs map[string]string) error {
	for _, e := range builtInEvaluators {
		var configID *string
		if id, ok := fieldIDs[e.name]; ok {
			configID = &id
		}
		err := addBuiltInEvaluator(ctx, tx, InsertBuiltInEvaluatorParams{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, Name: e.name, ConfigID: configID,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// ListEvaluators returns the evaluators of a project.
func (s *Service) ListEvaluators(ctx context.Context, c tenant.Context, projectID string) (out []EvaluatorView, err error) {
	err = s.inProject(ctx, c, projectID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		rows, err := evaluators(ctx, tx, c.TenantID, projectID, nil)
		out = slicesx.Map(rows, evaluatorView)
		return err
	})
	return out, err
}

// onEvaluator is inProject for a use case on one evaluator.
func (s *Service) onEvaluator(ctx context.Context, c tenant.Context, projectID, evaluatorID string, o db.Options,
	fn func(context.Context, db.TenantTx) error,
) error {
	if !textx.IsStorable(evaluatorID) {
		return apierr.NewNotFound(evaluatorNotFoundMessage)
	}
	return s.inProject(ctx, c, projectID, o, fn)
}

// NewEvaluator is an evaluator a project adds for one of its fields.
type NewEvaluator struct{ Name, FieldID, Instructions string }

// CreateEvaluator adds an evaluator with its first prompt.
func (s *Service) CreateEvaluator(ctx context.Context, c tenant.Context, projectID string, n NewEvaluator) (out EvaluatorView, err error) {
	name, err := trimName(n.Name)
	if err != nil {
		return out, err
	}
	if err := checkInstructions(n.Instructions); err != nil {
		return out, err
	}
	createdBy := c.AuditRef()
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return out, err
	}
	err = s.inProject(ctx, c, projectID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		f, err := judgeField(ctx, tx, c.TenantID, projectID, n.FieldID)
		if err != nil {
			return err
		}
		row, err := addEvaluator(ctx, tx, InsertEvaluatorParams{
			ID: uuid.NewString(), TenantID: c.TenantID, ProjectID: projectID, Name: name, ConfigID: &f.ID,
		})
		if err != nil {
			return err
		}
		if err := writeVersion(ctx, tx, row, n.Instructions, &createdBy); err != nil {
			return err
		}
		if out, err = readEvaluator(ctx, tx, c.TenantID, projectID, row.ID); err != nil {
			return err
		}
		e := evaluatorEvent(audit.EvaluatorCreated, projectID, out)
		e.After = evaluatorFields(out)
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// judgeField is the field a new evaluator may score: NOT_FOUND when the project has none, VALIDATION when a judge
// cannot score it.
func judgeField(ctx context.Context, tx db.TenantTx, tenantID, projectID, fieldID string) (ScoreConfig, error) {
	if !textx.IsStorable(fieldID) {
		return ScoreConfig{}, apierr.NewNotFound(fieldNotFoundMessage)
	}
	f, err := find(ctx, tx, tenantID, projectID, fieldID)
	if err == nil && (f.ArchivedAt != nil || f.ValueType == TypeText || f.AppliesTo != AppliesAnswer) {
		err = apierr.NewInvalid(judgeFieldMessage, "fieldId")
	}
	return f, err
}

func evaluatorEvent(action audit.Action, projectID string, v EvaluatorView) audit.Event {
	return audit.Event{Action: action, ProjectID: projectID, TargetID: v.ID, TargetLabel: v.Name}
}

// evaluatorFields is what the audit trail holds of an evaluator.
func evaluatorFields(v EvaluatorView) audit.EvaluatorFields {
	out := audit.EvaluatorFields{Name: v.Name, FieldID: v.FieldID}
	if v.Version != nil {
		out.PromptVersion = v.Version.Version
	}
	return out
}

func readEvaluator(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) (EvaluatorView, error) {
	row, err := evaluator(ctx, tx, tenantID, projectID, id)
	if err != nil {
		return EvaluatorView{}, err
	}
	return evaluatorView(row), nil
}

// writeVersion stores a text as the next version of an evaluator and makes it the one in use.
func writeVersion(ctx context.Context, tx db.TenantTx, e Evaluator, instructions string, createdBy *string) error {
	v, err := addVersion(ctx, tx, e, instructions, createdBy)
	if err != nil {
		return err
	}
	return useVersion(ctx, tx, e, &v.ID)
}

// EditPrompt changes the prompt of an evaluator: a new text is a new version, an empty one goes back to the built-in
// prompt, and the text in use stays as it is. An evaluator with no built-in prompt cannot be emptied.
func (s *Service) EditPrompt(ctx context.Context, c tenant.Context, projectID, evaluatorID, instructions string) (out EvaluatorView, err error) {
	empty := isBlank(instructions)
	if !empty {
		if err := checkInstructions(instructions); err != nil {
			return out, err
		}
	}
	createdBy := c.AuditRef()
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return out, err
	}
	return s.changeEvaluator(ctx, c, projectID, evaluatorID, nil, func(ctx context.Context, tx db.TenantTx, row Evaluator) error {
		current, err := readEvaluator(ctx, tx, c.TenantID, projectID, row.ID)
		if err != nil {
			return err
		}
		switch {
		case empty && !current.BuiltIn:
			return apierr.NewInvalid("this evaluator has no built-in prompt: write one", "instructions")
		case empty:
			err = useVersion(ctx, tx, row, nil)
		case current.Version == nil || current.Instructions != instructions:
			err = writeVersion(ctx, tx, row, instructions, &createdBy)
		}
		if err != nil {
			return err
		}
		after, err := readEvaluator(ctx, tx, c.TenantID, projectID, row.ID)
		if err != nil {
			return err
		}
		e := evaluatorEvent(audit.EvaluatorUpdated, projectID, after)
		e.Before, e.After = evaluatorFields(current), evaluatorFields(after)
		return rec.Record(ctx, tx, e)
	})
}

// changeEvaluator runs fn on an evaluator it holds the lock of, and returns the evaluator as fn left it. first, when
// there is one, takes the locks that come before it.
func (s *Service) changeEvaluator(ctx context.Context, c tenant.Context, projectID, evaluatorID string,
	first func(context.Context, db.TenantTx) error, fn func(context.Context, db.TenantTx, Evaluator) error,
) (out EvaluatorView, err error) {
	err = s.onEvaluator(ctx, c, projectID, evaluatorID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		if first != nil {
			if err := first(ctx, tx); err != nil {
				return err
			}
		}
		row, err := lockEvaluatorRow(ctx, tx, c.TenantID, projectID, evaluatorID)
		if err != nil {
			return err
		}
		if err := fn(ctx, tx, row); err != nil {
			return err
		}
		out, err = readEvaluator(ctx, tx, c.TenantID, projectID, row.ID)
		return err
	})
	return out, err
}

// SetDefaultModel sets the connection and the model a run of the evaluator is offered; two empty texts remove them.
// The connection is one of the project.
func (s *Service) SetDefaultModel(ctx context.Context, c tenant.Context, projectID, evaluatorID, connectionID, model string,
) (out EvaluatorView, err error) {
	model = strings.TrimSpace(model)
	clearing := connectionID == "" && model == ""
	switch {
	case clearing:
	case connectionID == "":
		return out, apierr.NewInvalid(noDefaultConnection, "connectionId")
	case !validModel(model):
		return out, apierr.NewInvalid(modelNameMessage, "model")
	case !textx.IsStorable(connectionID):
		return out, apierr.NewNotFound(connectionNotFoundMessage)
	}
	// The connection is held before the evaluator: its deletion takes the two in this order.
	hold := func(ctx context.Context, tx db.TenantTx) error {
		if clearing {
			return nil
		}
		return holdConnection(ctx, tx, c.TenantID, projectID, connectionID)
	}
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return out, err
	}
	return s.changeEvaluator(ctx, c, projectID, evaluatorID, hold, func(ctx context.Context, tx db.TenantTx, row Evaluator) error {
		next := DefaultModel{ConnectionID: ptrx.NilIfZero(connectionID), Model: ptrx.NilIfZero(model)}
		if err := setDefaultModel(ctx, tx, row, next); err != nil {
			return err
		}
		return rec.Record(ctx, tx, audit.Event{
			Action: audit.EvaluatorDefaultModelSet, ProjectID: projectID, TargetID: row.ID, TargetLabel: row.Name,
			Before: audit.DefaultModelFields{ConnectionID: row.DefaultConnectionID, Model: row.DefaultModel},
			After:  audit.DefaultModelFields{ConnectionID: next.ConnectionID, Model: next.Model},
		})
	})
}

// ListPromptVersions returns the stored prompts of an evaluator, newest first.
func (s *Service) ListPromptVersions(ctx context.Context, c tenant.Context, projectID, evaluatorID string) (out []PromptVersion, err error) {
	err = s.onEvaluator(ctx, c, projectID, evaluatorID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		if _, err := evaluator(ctx, tx, c.TenantID, projectID, evaluatorID); err != nil {
			return err
		}
		rows, err := versions(ctx, tx, ListVersionsParams{TenantID: c.TenantID, ProjectID: projectID, EvaluatorID: evaluatorID})
		out = make([]PromptVersion, len(rows))
		for i, v := range rows {
			out[i] = versionOf(v)
		}
		return err
	})
	return out, err
}
