package audit

import "encoding/json"

// Fields is the allowlist: the only data of a target the trail may hold. Every implementation is in this file, and none
// has a secret.
type Fields interface{ auditFields() }

// OrganizationFields of an organization.
type OrganizationFields struct {
	Name *string `json:"name,omitempty"`
	Slug *string `json:"slug,omitempty"`
	Logo *string `json:"logo,omitempty"`
}

// OwnerFields is who owns an organization.
type OwnerFields struct {
	OwnerUserID string `json:"ownerUserId"`
}

// MemberFields of a membership or an invitation.
type MemberFields struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

// NameFields is a target that only its name describes.
type NameFields struct {
	Name string `json:"name"`
}

// ProjectFields of a project.
type ProjectFields struct {
	Name              string `json:"name"`
	Kind              string `json:"kind"`
	StoreText         bool   `json:"storeText"`
	TextRetentionDays int32  `json:"textRetentionDays"`
}

// EnvironmentFields of an environment; a nil retention keeps the ledger forever.
type EnvironmentFields struct {
	Name                string `json:"name"`
	LedgerRetentionDays *int32 `json:"ledgerRetentionDays"`
}

// KeyFields names a key: its id, name and public prefix, never its secret.
type KeyFields struct {
	ID     string `json:"keyId"`
	Name   string `json:"name"`
	Prefix string `json:"prefix"`
	// Role is the role of a service key.
	Role string `json:"role,omitempty"`
}

// AlertRuleFields of an alert rule.
type AlertRuleFields struct {
	Name          string          `json:"name"`
	Metric        string          `json:"metric"`
	Stat          string          `json:"stat"`
	Filter        json.RawMessage `json:"filter"`
	Comparator    string          `json:"comparator"`
	Threshold     float64         `json:"threshold"`
	WindowSeconds int32           `json:"windowSeconds"`
	MinSamples    int32           `json:"minSamples"`
	Severity      string          `json:"severity"`
	RepeatSeconds *int32          `json:"repeatSeconds"`
	Enabled       bool            `json:"enabled"`
	SilencedUntil *string         `json:"silencedUntil"`
	ChannelIDs    []string        `json:"channelIds"`
}

// AlertChannelFields of an alert channel; its URL and signing secret are secrets.
type AlertChannelFields struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Recipients []string `json:"recipients"`
}

// LLMConnectionFields of a model connection; its key is a secret.
type LLMConnectionFields struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	BaseURL  string `json:"baseUrl"`
}

// ModelPriceFields of a model price.
type ModelPriceFields struct {
	Provider      string  `json:"provider"`
	Model         string  `json:"model"`
	ValidFrom     *string `json:"validFrom"`
	InputUSD      string  `json:"inputUsd"`
	OutputUSD     string  `json:"outputUsd"`
	CacheReadUSD  *string `json:"cacheReadUsd"`
	CacheWriteUSD *string `json:"cacheWriteUsd"`
}

// ScoreFieldFields of a score field.
type ScoreFieldFields struct {
	Name        string `json:"name"`
	ValueType   string `json:"valueType"`
	AppliesTo   string `json:"appliesTo"`
	Description string `json:"description"`
	Position    int32  `json:"position"`
	Annotatable bool   `json:"annotatable"`
	Archived    bool   `json:"archived"`
}

// EvaluatorFields of an evaluator; its prompt is named by its version, 0 for the built-in one.
type EvaluatorFields struct {
	Name          string `json:"name"`
	FieldID       string `json:"fieldId"`
	PromptVersion int    `json:"promptVersion"`
}

// DefaultModelFields is the model an evaluator offers.
type DefaultModelFields struct {
	ConnectionID *string `json:"connectionId"`
	Model        *string `json:"model"`
}

// VariantFields is one version a publication serves.
type VariantFields struct {
	Version int32 `json:"version"`
	Weight  int32 `json:"weight"`
}

// PublicationFields is what an environment serves of a prompt.
type PublicationFields struct {
	Variants []VariantFields `json:"variants"`
}

func (OrganizationFields) auditFields()  {}
func (OwnerFields) auditFields()         {}
func (MemberFields) auditFields()        {}
func (NameFields) auditFields()          {}
func (ProjectFields) auditFields()       {}
func (EnvironmentFields) auditFields()   {}
func (KeyFields) auditFields()           {}
func (AlertRuleFields) auditFields()     {}
func (AlertChannelFields) auditFields()  {}
func (LLMConnectionFields) auditFields() {}
func (ModelPriceFields) auditFields()    {}
func (ScoreFieldFields) auditFields()    {}
func (EvaluatorFields) auditFields()     {}
func (DefaultModelFields) auditFields()  {}
func (PublicationFields) auditFields()   {}
