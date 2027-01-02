package alerts

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ChannelBody is an alert channel, without its URL and secret.
type ChannelBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type" enum:"email,slack,webhook"`
	// Hint is the host and the last characters of the URL; empty for email.
	Hint string `json:"hint"`
	// Recipients is the user ids of an email channel.
	Recipients []string `json:"recipients" nullable:"false"`
	// SecretState is needs_new_secret when what is stored can no longer be opened: enter the URL again, and rotate the
	// secret of a webhook.
	SecretState string `json:"secretState" enum:"ok,needs_new_secret"`
	// LastDelivery is the newest message of the channel; null when there was none.
	LastDelivery api.Nullable[LastDeliveryBody] `json:"lastDelivery"`
	CreatedAt    string                         `json:"createdAt" format:"date-time"`
	UpdatedAt    string                         `json:"updatedAt" format:"date-time"`
}

// LastDeliveryBody is how the newest message of a channel went.
type LastDeliveryBody struct {
	Event  string `json:"event" enum:"firing,repeat,resolved,test"`
	Status string `json:"status" enum:"pending,sent,failed,superseded"`
	// At is when it was sent, or written when it was not.
	At         string `json:"at" format:"date-time"`
	HTTPStatus *int32 `json:"httpStatus" nullable:"true"`
	Reason     string `json:"reason" doc:"Why it was not sent; empty when it was. On a pending delivery, sending means a send in progress."`
}

func toChannel(c Channel) ChannelBody {
	out := ChannelBody{
		ID: c.ID, Name: c.Name, Type: c.Type, Hint: c.TargetHint, Recipients: append([]string{}, c.Recipients...),
		SecretState: c.SecretState, CreatedAt: wire.ISO(c.CreatedAt), UpdatedAt: wire.ISO(c.UpdatedAt),
	}
	if d := c.Last; d != nil {
		at := d.CreatedAt
		if d.SentAt != nil {
			at = *d.SentAt
		}
		out.LastDelivery = api.Some(LastDeliveryBody{
			Event: d.Event, Status: shownStatus(d.Status, d.LastReason), At: wire.ISO(at), HTTPStatus: d.LastStatus, Reason: d.LastReason,
		})
	}
	return out
}

// ChannelSecretBody is a channel with the signing secret just made for a webhook, which is not shown again.
type ChannelSecretBody struct {
	ChannelBody
	SigningSecret string `json:"signingSecret,omitempty"`
}

func toChannelSecret(c channelWithSecret) ChannelSecretBody {
	return ChannelSecretBody{ChannelBody: toChannel(c.channel), SigningSecret: c.secret}
}

// ChannelTestBody says how a test message went.
type ChannelTestBody struct {
	OK         bool   `json:"ok"`
	HTTPStatus *int32 `json:"httpStatus" nullable:"true"`
	// Reason is why it did not arrive; empty when it did.
	Reason string `json:"reason"`
}

func toChannelTest(r TestResult) ChannelTestBody {
	return ChannelTestBody{OK: r.OK, HTTPStatus: r.Status, Reason: r.Reason}
}
