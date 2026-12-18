package organizations

import (
	"encoding/json"
	"time"
)

// msTime marshals as a JavaScript date: ISO 8601 with milliseconds.
type msTime time.Time

// MarshalJSON implements json.Marshaler.
func (t msTime) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Time(t).UTC().Format("2006-01-02T15:04:05.000Z"))
}

type orgJSON struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Slug      string          `json:"slug"`
	CreatedAt msTime          `json:"createdAt"`
	Logo      *string         `json:"logo"`
	Metadata  json.RawMessage `json:"metadata,omitempty"`
}

// metadataJSON is the stored metadata (a JSON document in a text column) as JSON; absent when there is none.
func metadataJSON(m *string) json.RawMessage {
	if m == nil || !json.Valid([]byte(*m)) {
		return nil
	}
	return json.RawMessage(*m)
}

func orgOut(o Organization) orgJSON {
	return orgJSON{ID: o.ID, Name: o.Name, Slug: o.Slug, CreatedAt: msTime(o.CreatedAt), Logo: o.Logo, Metadata: metadataJSON(o.Metadata)}
}

func orgsOut(list []Organization) []orgJSON {
	out := make([]orgJSON, len(list))
	for i, o := range list {
		out[i] = orgOut(o)
	}
	return out
}

type userJSON struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email string  `json:"email"`
	Image *string `json:"image"`
}

type memberJSON struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organizationId"`
	UserID         string    `json:"userId"`
	Role           string    `json:"role"`
	CreatedAt      msTime    `json:"createdAt"`
	User           *userJSON `json:"user,omitempty"`
}

func memberOut(m Member) memberJSON {
	return memberJSON{ID: m.ID, OrganizationID: m.OrganizationID, UserID: m.UserID, Role: m.Role, CreatedAt: msTime(m.CreatedAt)}
}

func memberUserOut(m MemberUser) memberJSON {
	return memberJSON{
		ID: m.ID, OrganizationID: m.OrganizationID, UserID: m.UserID, Role: m.Role, CreatedAt: msTime(m.CreatedAt),
		User: &userJSON{ID: m.UserID, Name: m.UserName, Email: m.UserEmail, Image: m.UserImage},
	}
}

func membersOut(list []MemberUser) []memberJSON {
	out := make([]memberJSON, len(list))
	for i, m := range list {
		out[i] = memberUserOut(m)
	}
	return out
}

type invitationJSON struct {
	ID             string  `json:"id"`
	OrganizationID string  `json:"organizationId"`
	Email          string  `json:"email"`
	Role           *string `json:"role"`
	Status         string  `json:"status"`
	ExpiresAt      msTime  `json:"expiresAt"`
	CreatedAt      msTime  `json:"createdAt"`
	InviterID      string  `json:"inviterId"`
}

func invitationOut(i Invitation) invitationJSON {
	return invitationJSON{
		ID: i.ID, OrganizationID: i.OrganizationID, Email: i.Email, Role: i.Role, Status: i.Status,
		ExpiresAt: msTime(i.ExpiresAt), CreatedAt: msTime(i.CreatedAt), InviterID: i.InviterID,
	}
}

func invitationsOut(list []Invitation) []invitationJSON {
	out := make([]invitationJSON, len(list))
	for i, inv := range list {
		out[i] = invitationOut(inv)
	}
	return out
}
