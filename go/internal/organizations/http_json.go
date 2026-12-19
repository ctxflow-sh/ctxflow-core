package organizations

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// OrgJSON is an organization on the wire (exported so the types that embed it flatten in the contract).
type OrgJSON struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Slug      string  `json:"slug"`
	CreatedAt string  `json:"createdAt" format:"date-time"`
	Logo      *string `json:"logo" nullable:"true"`
}

func orgOut(o Organization) OrgJSON {
	return OrgJSON{ID: o.ID, Name: o.Name, Slug: o.Slug, CreatedAt: wire.ISO(o.CreatedAt), Logo: o.Logo}
}

func orgsOut(list []Organization) []OrgJSON {
	out := make([]OrgJSON, len(list))
	for i, o := range list {
		out[i] = orgOut(o)
	}
	return out
}

type userJSON struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email string  `json:"email"`
	Image *string `json:"image" nullable:"true"`
}

// MemberJSON is a membership on the wire (exported so the types that embed it flatten in the contract).
type MemberJSON struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organizationId"`
	UserID         string `json:"userId"`
	Role           string `json:"role"`
	CreatedAt      string `json:"createdAt" format:"date-time"`
}

type memberUserJSON struct {
	MemberJSON
	User userJSON `json:"user"`
}

func memberOut(m Member) MemberJSON {
	return MemberJSON{ID: m.ID, OrganizationID: m.OrganizationID, UserID: m.UserID, Role: m.Role, CreatedAt: wire.ISO(m.CreatedAt)}
}

func memberUserOut(m MemberUser) memberUserJSON {
	return memberUserJSON{
		MemberJSON: MemberJSON{ID: m.ID, OrganizationID: m.OrganizationID, UserID: m.UserID, Role: m.Role, CreatedAt: wire.ISO(m.CreatedAt)},
		User:       userJSON{ID: m.UserID, Name: m.UserName, Email: m.UserEmail, Image: m.UserImage},
	}
}

func membersOut(list []MemberUser) []memberUserJSON {
	out := make([]memberUserJSON, len(list))
	for i, m := range list {
		out[i] = memberUserOut(m)
	}
	return out
}

// InvitationJSON is an invitation on the wire (exported so the types that embed it flatten in the contract).
type InvitationJSON struct {
	ID             string  `json:"id"`
	OrganizationID string  `json:"organizationId"`
	Email          string  `json:"email"`
	Role           *string `json:"role" nullable:"true"`
	Status         string  `json:"status"`
	ExpiresAt      string  `json:"expiresAt" format:"date-time"`
	CreatedAt      string  `json:"createdAt" format:"date-time"`
	InviterID      string  `json:"inviterId"`
}

func invitationOut(i Invitation) InvitationJSON {
	return InvitationJSON{
		ID: i.ID, OrganizationID: i.OrganizationID, Email: i.Email, Role: i.Role, Status: i.Status,
		ExpiresAt: wire.ISO(i.ExpiresAt), CreatedAt: wire.ISO(i.CreatedAt), InviterID: i.InviterID,
	}
}

func invitationsOut(list []Invitation) []InvitationJSON {
	out := make([]InvitationJSON, len(list))
	for i, inv := range list {
		out[i] = invitationOut(inv)
	}
	return out
}
