package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/egress"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
)

// Mailer sends the email of a delivery; the mail package implements it.
type Mailer interface {
	Configured() bool
	Send(ctx context.Context, msg mail.Message) error
}

// ChannelConfig is what the server settings say about the channels.
type ChannelConfig struct {
	// AuthSecret seals the stored URLs and signing secrets.
	AuthSecret string
	// AllowPrivate is the setting of the operator that lets a webhook be on a private address and use http.
	AllowPrivate bool
	// SlackOrigin replaces the origin of Slack in the test build; empty otherwise.
	SlackOrigin string
}

// sendTimeout limits the whole of one attempt, all the recipients of an email together.
const sendTimeout = 30 * time.Second

// sender makes the calls of the channels. It holds no transaction.
type sender struct {
	cfg    ChannelConfig
	mailer Mailer
	log    *slog.Logger
}

func (s sender) slackOrigin() string {
	if s.cfg.SlackOrigin != "" {
		return s.cfg.SlackOrigin
	}
	return slackOrigin
}

// policy is the addresses a channel of the type may connect to.
func (s sender) policy(channelType string) egress.Policy {
	if (channelType == channelWebhook && s.cfg.AllowPrivate) || (channelType == channelSlack && s.cfg.SlackOrigin != "") {
		return egress.PublicOrPrivateAddr
	}
	return egress.PublicEndpointAddr
}

// open is a stored secret of a channel; false when it cannot be opened with the secret of the server.
func (s sender) open(sealed *string) (string, bool) {
	if sealed == nil {
		return "", false
	}
	return secretbox.Decrypt(*sealed, s.cfg.AuthSecret)
}

// secretState says whether the secrets the channel stores can still be used.
func (s sender) secretState(c AlertChannel) string {
	for _, sealed := range []*string{c.TargetSealed, c.SigningSealed} {
		if sealed == nil {
			continue
		}
		if _, ok := s.open(sealed); !ok {
			return secretNeedsRenewal
		}
	}
	return secretOK
}

// send makes one attempt to tell m on the channel; emails is the addresses of an email channel.
func (s sender) send(ctx context.Context, c AlertChannel, emails []string, m Message) attempt {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if c.Type == channelEmail {
		return s.sendMail(ctx, c, emails, m)
	}
	target, ok := s.open(c.TargetSealed)
	if !ok {
		return attempt{reason: reasonNeedsSecret}
	}
	// A URL over http is stored while the operator allows it, and is not called once they do not.
	if c.Type == channelWebhook && !s.cfg.AllowPrivate && !isHTTPS(target) {
		return unanswered(egress.ErrRefused)
	}
	var payload any = m
	if c.Type == channelSlack {
		slack, err := slackMessage(m, c.Name)
		if err != nil {
			return s.unwritten(m, err)
		}
		payload = slack
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return s.unwritten(m, err)
	}
	header := map[string]string{"Content-Type": "application/json"}
	if c.Type == channelWebhook && !s.sign(header, c, m.ID, body) {
		return attempt{reason: reasonNeedsSecret}
	}
	status, err := egress.Post(ctx, s.policy(c.Type), target, header, body)
	if err != nil {
		return unanswered(err)
	}
	return answered(status)
}

// unwritten is the attempt of a message that cannot be written: no later one would be.
func (s sender) unwritten(m Message, err error) attempt {
	s.log.Error("alert message not encoded", "delivery", m.ID, "err", err)
	return attempt{reason: reasonRejected}
}

// sign adds the signature of a webhook message to header; false when the secret of the channel cannot be used.
func (s sender) sign(header map[string]string, c AlertChannel, id string, body []byte) bool {
	secret, ok := s.open(c.SigningSealed)
	if !ok {
		return false
	}
	signed, err := signatureHeaders(secret, id, time.Now(), body)
	if err != nil {
		return false
	}
	maps.Copy(header, signed)
	return true
}

// unanswered is the attempt that got no answer: a later one may get it.
func unanswered(err error) attempt {
	switch {
	case errors.Is(err, egress.ErrRefused):
		return attempt{retry: true, reason: reasonRefused}
	case errors.Is(err, egress.ErrTimeout):
		return attempt{retry: true, reason: reasonTimeout}
	}
	return attempt{retry: true, reason: reasonUnreachable}
}

// sendMail writes to each address. It counts as sent when one got it, so that a retry does not repeat the email to
// those that did.
func (s sender) sendMail(ctx context.Context, c AlertChannel, emails []string, m Message) attempt {
	if len(emails) == 0 {
		return attempt{reason: reasonNoRecipients}
	}
	subject, text, err := emailText(m, c.Name)
	if err != nil {
		return s.unwritten(m, err)
	}
	sent := 0
	for _, to := range emails {
		if err := s.mailer.Send(ctx, mail.Message{To: to, Subject: subject, Text: text}); err != nil {
			s.log.Warn("alert email not sent", "delivery", m.ID, "err", err)
			continue
		}
		sent++
	}
	switch sent {
	case 0:
		return attempt{retry: true, reason: reasonMail}
	case len(emails):
		return attempt{sent: true}
	}
	return attempt{sent: true, reason: reasonSomeMail}
}
