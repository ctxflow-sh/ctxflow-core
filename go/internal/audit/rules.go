// Package audit records who changed what in an organization and its projects. A row is written in the transaction of the
// change, only for an organization licensed to record, and holds only the fields of the allowlist (Fields).
package audit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// actorKind is what acted.
type actorKind string

const (
	actorUser       actorKind = "user"
	actorServiceKey actorKind = "service_key"
	actorSystem     actorKind = "system"
)

// Actor is who did the change.
type Actor struct {
	kind actorKind
	id   string
}

// UserActor is a signed-in user (or a personal token acting as its owner).
func UserActor(id string) Actor { return Actor{kind: actorUser, id: id} }

// ServiceKeyActor is a service key.
func ServiceKeyActor(id string) Actor { return Actor{kind: actorServiceKey, id: id} }

// SystemActor is the server itself.
func SystemActor() Actor { return Actor{kind: actorSystem} }

// ActorFromRef reads the text of an audit column (tenant.Context.AuditRef): a user id, or "service:<key id>".
func ActorFromRef(ref string) Actor {
	if id, ok := strings.CutPrefix(ref, "service:"); ok {
		return ServiceKeyActor(id)
	}
	return UserActor(ref)
}

// Action is the name of a recorded change. The names are a contract with who reads the trail.
type Action string

// The recorded actions.
const (
	OrganizationUpdated              Action = "organization.updated"
	OrganizationDeleted              Action = "organization.deleted"
	OrganizationRestored             Action = "organization.restored"
	OrganizationPurgeRequested       Action = "organization.purge_requested"
	OrganizationOwnershipTransferred Action = "organization.ownership_transferred"
	MemberRoleUpdated                Action = "member.role_updated"
	MemberRemoved                    Action = "member.removed"
	MemberLeft                       Action = "member.left"
	InvitationCreated                Action = "invitation.created"
	InvitationCancelled              Action = "invitation.cancelled"
	InvitationAccepted               Action = "invitation.accepted"
	ProjectCreated                   Action = "project.created"
	ProjectRenamed                   Action = "project.renamed"
	ProjectSettingsUpdated           Action = "project.settings_updated"
	ProjectDeleted                   Action = "project.deleted"
	ProjectRestored                  Action = "project.restored"
	ProjectPurgeRequested            Action = "project.purge_requested"
	EnvironmentCreated               Action = "environment.created"
	EnvironmentRenamed               Action = "environment.renamed"
	EnvironmentSettingsUpdated       Action = "environment.settings_updated"
	EnvironmentDeleted               Action = "environment.deleted"
	EnvironmentRestored              Action = "environment.restored"
	EnvironmentPurgeRequested        Action = "environment.purge_requested"
	IngestKeyCreated                 Action = "api_key.created"
	IngestKeyRevoked                 Action = "api_key.revoked"
	IngestKeyRotated                 Action = "api_key.rotated"
	ServiceKeyCreated                Action = "service_key.created"
	ServiceKeyRevoked                Action = "service_key.revoked"
	PersonalTokenCreated             Action = "personal_token.created"
	PersonalTokenRevoked             Action = "personal_token.revoked"
	AlertRuleCreated                 Action = "alert_rule.created"
	AlertRuleUpdated                 Action = "alert_rule.updated"
	AlertRuleDeleted                 Action = "alert_rule.deleted"
	AlertChannelCreated              Action = "alert_channel.created"
	AlertChannelUpdated              Action = "alert_channel.updated"
	AlertChannelDeleted              Action = "alert_channel.deleted"
	AlertChannelSecretRotated        Action = "alert_channel.secret_rotated"
	LLMConnectionCreated             Action = "llm_connection.created"
	LLMConnectionUpdated             Action = "llm_connection.updated"
	LLMConnectionDeleted             Action = "llm_connection.deleted"
	ModelPriceCreated                Action = "model_price.created"
	ModelPriceReplaced               Action = "model_price.replaced"
	ModelPriceDeleted                Action = "model_price.deleted"
	ScoreFieldCreated                Action = "score_field.created"
	ScoreFieldUpdated                Action = "score_field.updated"
	ScoreFieldArchived               Action = "score_field.archived"
	ScoreFieldRestored               Action = "score_field.restored"
	EvaluatorCreated                 Action = "evaluator.created"
	EvaluatorUpdated                 Action = "evaluator.updated"
	EvaluatorDefaultModelSet         Action = "evaluator.default_model_set"
	PromptPublished                  Action = "prompt.published"
	ErasureRequested                 Action = "erasure.requested"
	ErasureCancelled                 Action = "erasure.cancelled"
)

// Event is one change to record. Before and After hold the allowlisted fields of the target: a create has only After, a
// delete only Before, and of an update only the fields that differ are stored.
type Event struct {
	ProjectID, EnvironmentID string
	Action                   Action
	// TargetID is the id of what changed; TargetLabel its name at the time, "" for none.
	TargetID, TargetLabel string
	Before, After         Fields
	// Secrets are the secret fields that changed; their values never get here.
	Secrets []Secret
}

// targetType is the kind of thing an action changes: the part of its name before the dot.
func (a Action) targetType() string {
	name, _, _ := strings.Cut(string(a), ".")
	return name
}

// Secret is a secret field that was set, replaced or removed.
type Secret struct {
	field    string
	had, has bool
}

// SecretSet is a secret that did not exist before.
func SecretSet(field string) Secret { return Secret{field: field, has: true} }

// SecretReplaced is a secret that got a new value.
func SecretReplaced(field string) Secret { return Secret{field: field, had: true, has: true} }

// SecretRemoved is a secret that is gone.
func SecretRemoved(field string) Secret { return Secret{field: field, had: true} }

// hidden is what stands for a secret value.
var hidden = json.RawMessage(`"changed"`)

// change is the values of one field; an absent side is not stored.
type change struct {
	From json.RawMessage `json:"from,omitempty"`
	To   json.RawMessage `json:"to,omitempty"`
}

// encodeChanges is the `changes` document of an event: the fields that differ between before and after, and the secrets.
func encodeChanges(e Event) ([]byte, error) {
	before, err := valuesOf(e.Before)
	if err != nil {
		return nil, err
	}
	after, err := valuesOf(e.After)
	if err != nil {
		return nil, err
	}
	out := map[string]change{}
	for name, from := range before {
		if !bytes.Equal(from, orNull(after[name])) {
			out[name] = change{From: from, To: after[name]}
		}
	}
	for name, to := range after {
		if _, ok := before[name]; !ok && !bytes.Equal(to, null) {
			out[name] = change{To: to}
		}
	}
	for _, s := range e.Secrets {
		var c change
		if s.had {
			c.From = hidden
		}
		if s.has {
			c.To = hidden
		}
		out[s.field] = c
	}
	doc, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode audit changes: %w", err)
	}
	return doc, nil
}

var null = json.RawMessage(`null`)

func orNull(v json.RawMessage) json.RawMessage {
	if v == nil {
		return null
	}
	return v
}

// valuesOf is the fields of f by name; none for nil.
func valuesOf(f Fields) (map[string]json.RawMessage, error) {
	if f == nil {
		return nil, nil
	}
	doc, err := json.Marshal(f)
	if err != nil {
		return nil, fmt.Errorf("encode audit fields: %w", err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(doc, &out); err != nil {
		return nil, fmt.Errorf("decode audit fields: %w", err)
	}
	return out, nil
}
