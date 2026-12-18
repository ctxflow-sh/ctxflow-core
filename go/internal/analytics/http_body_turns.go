package analytics

import "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"

// ConversationSummaryBody is a conversation as the list shows it on the wire.
type ConversationSummaryBody struct {
	ID                       string                    `json:"id"`
	Ref                      string                    `json:"ref"`
	Key                      string                    `json:"key"`
	Agent                    api.Nullable[AgentRef]    `json:"agent"`
	PrincipalRef             *string                   `json:"principalRef" nullable:"true"`
	FirstSeen                string                    `json:"firstSeen"`
	LastSeen                 string                    `json:"lastSeen"`
	TurnCount                int                       `json:"turnCount"`
	Topics                   ConversationTopics        `json:"topics"`
	Title                    *string                   `json:"title" nullable:"true"`
	OmissionsByKind          OmissionCounts            `json:"omissionsByKind"`
	OmissionKindsUnavailable []UnavailableOmissionKind `json:"omissionKindsUnavailable"`
}

// ConversationPageBody is one page of conversations on the wire.
type ConversationPageBody struct {
	Items                    []ConversationSummaryBody `json:"items"`
	NextCursor               *string                   `json:"nextCursor" nullable:"true"`
	OmissionKindsUnavailable []UnavailableOmissionKind `json:"omissionKindsUnavailable"`
}

func conversationPageBody(p ConversationPage) ConversationPageBody {
	items := make([]ConversationSummaryBody, len(p.Items))
	for i, c := range p.Items {
		items[i] = ConversationSummaryBody{
			ID: c.ID, Ref: c.Ref, Key: c.Key, Agent: nullableOf(c.Agent), PrincipalRef: c.PrincipalRef, FirstSeen: c.FirstSeen,
			LastSeen: c.LastSeen, TurnCount: c.TurnCount, Topics: c.Topics, Title: c.Title, OmissionsByKind: c.OmissionsByKind,
			OmissionKindsUnavailable: c.OmissionKindsUnavailable,
		}
	}
	return ConversationPageBody{Items: items, NextCursor: p.NextCursor, OmissionKindsUnavailable: p.OmissionKindsUnavailable}
}
