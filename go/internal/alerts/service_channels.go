package alerts

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/egress"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Meter takes a unit of a per-day limit of an organization.
type Meter interface {
	ConsumeDaily(ctx context.Context, tenantID string, name limits.Name, at time.Time) (bool, error)
}

// Channels is what the use cases of the channels need.
type Channels struct {
	Config ChannelConfig
	Mailer Mailer
	Meter  Meter
	// BaseURL is the public URL of the app, for the link of a message.
	BaseURL string
}

const (
	mailNotConfigured = "This server has no email configured"
	testLimitReached  = "Daily limit of alert tests reached for this organization. Try again after 00:00 UTC."

	// signingKeySize is the bytes of the key of a webhook signature.
	signingKeySize = 32

	// urlSecret and signingSecret name the secrets of a channel in the audit trail.
	urlSecret     = "url"
	signingSecret = "signingSecret"
)

// Channel is a channel as it may be shown: without its URL and secret.
type Channel struct {
	AlertChannel
	SecretState string
	// Last is the newest delivery of the channel, nil when it has none.
	Last *AlertDelivery
}

// NewChannel is a channel to add to a project.
type NewChannel struct {
	Name, Type, URL string
	Recipients      []string
}

// ChannelPatch is a change of a channel; a nil field stays. The type cannot change.
type ChannelPatch struct {
	Name, URL  *string
	Recipients []string
}

// channelTarget is what a channel stores of where it sends.
type channelTarget struct {
	sealed, signing *string
	hint            string
}

func (s *Service) channels(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) ([]Channel, error) {
	rows, err := queryChannels(ctx, tx, ListChannelsParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	if err != nil {
		return nil, err
	}
	last, err := queryLastDeliveries(ctx, tx, LastDeliveriesParams{
		TenantID: tenantID, ProjectID: projectID, ChannelIds: slicesx.Map(rows, func(r AlertChannel) string { return r.ID }),
	})
	if err != nil {
		return nil, err
	}
	byChannel := map[string]*AlertDelivery{}
	for _, d := range last {
		byChannel[d.ChannelID] = &d
	}
	return slicesx.Map(rows, func(r AlertChannel) Channel {
		return Channel{AlertChannel: r, SecretState: s.sender.secretState(r), Last: byChannel[r.ID]}
	}), nil
}

func (s *Service) channel(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) (Channel, error) {
	found, err := s.channels(ctx, tx, tenantID, projectID, id)
	if err != nil {
		return Channel{}, err
	}
	if len(found) == 0 {
		return Channel{}, apierr.NewNotFound(channelNotFound)
	}
	return found[0], nil
}

// ListChannels is the channels of a project, oldest first.
func (s *Service) ListChannels(ctx context.Context, c tenant.Context, projectID string) ([]Channel, error) {
	return readProject(ctx, s, c, projectID, func(ctx context.Context, tx db.TenantTx) ([]Channel, error) {
		return s.channels(ctx, tx, c.TenantID, projectID, "")
	})
}

// GetChannel is one channel of a project.
func (s *Service) GetChannel(ctx context.Context, c tenant.Context, projectID, id string) (Channel, error) {
	return readOne(ctx, s, c, projectID, id, channelNotFound, s.channel)
}

// CreateChannel adds a channel to a project. A webhook gets a signing secret, which is returned only here.
func (s *Service) CreateChannel(ctx context.Context, c tenant.Context, projectID string, n NewChannel) (out Channel, secret string, err error) {
	name, err := names.Trim(n.Name, maxNameLength)
	if err != nil {
		return out, "", err
	}
	target, recipients, err := s.destination(ctx, n)
	if err != nil {
		return out, "", err
	}
	if n.Type == channelWebhook {
		if secret, target.signing, err = s.newSigningSecret(); err != nil {
			return out, "", err
		}
	}
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return Channel{}, "", err
	}
	err = projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		if err := admitNew(ctx, tx, c.TenantID, projectID, n.Type, recipients); err != nil {
			return err
		}
		row, err := addChannel(ctx, tx, InsertChannelParams{
			ID: uuid.NewString(), TenantID: c.TenantID, ProjectID: projectID, Name: name, Type: n.Type,
			Recipients: recipients, TargetSealed: target.sealed, TargetHint: target.hint, SigningSealed: target.signing,
			CreatedBy: new(c.AuditRef()),
		})
		if err != nil {
			return err
		}
		out = Channel{AlertChannel: row, SecretState: secretOK}
		return rec.Record(ctx, tx, channelCreated(out, target))
	})
	if err != nil {
		return Channel{}, "", err
	}
	return out, secret, nil
}

// admitNew is VALIDATION when the project cannot take a new channel of the type with those recipients.
func admitNew(ctx context.Context, tx db.TenantTx, tenantID, projectID, channelType string, recipients []string) error {
	if err := admitChannel(ctx, tx, tenantID, projectID); err != nil || channelType != channelEmail {
		return err
	}
	return requireRecipients(ctx, tx, tenantID, recipients)
}

// channelCreated is the audit event of a new channel: which secrets it was given, never their values.
func channelCreated(c Channel, target channelTarget) audit.Event {
	e := channelEvent(audit.AlertChannelCreated, c)
	e.After = channelFields(c)
	if target.sealed != nil {
		e.Secrets = append(e.Secrets, audit.SecretSet(urlSecret))
	}
	if target.signing != nil {
		e.Secrets = append(e.Secrets, audit.SecretSet(signingSecret))
	}
	return e
}

// destination validates where a new channel sends. It may look a name up, so it runs outside a transaction.
func (s *Service) destination(ctx context.Context, n NewChannel) (channelTarget, []string, error) {
	recipients := distinct(n.Recipients)
	if n.Type == channelEmail {
		if n.URL != "" {
			return channelTarget{}, nil, invalid("url", "an email channel takes no URL")
		}
		if err := s.requireMail(); err != nil {
			return channelTarget{}, nil, err
		}
		return channelTarget{}, recipients, checkRecipients(recipients)
	}
	if len(recipients) > 0 {
		return channelTarget{}, nil, invalid("recipients", "only an email channel takes recipients")
	}
	target, err := s.sealTarget(ctx, n.Type, n.URL)
	return target, recipients, err
}

func (s *Service) requireMail() error {
	if !s.sender.mailer.Configured() {
		return apierr.NewConflict(mailNotConfigured)
	}
	return nil
}

func checkRecipients(ids []string) error {
	if len(ids) < 1 || len(ids) > maxRecipients {
		return invalid("recipients", fmt.Sprintf("an email channel needs 1 to %d recipients", maxRecipients))
	}
	return nil
}

// requireRecipients is VALIDATION unless every id is a member of the organization with a verified email.
func requireRecipients(ctx context.Context, tx db.TenantTx, tenantID string, ids []string) error {
	found, err := queryVerifiedMembers(ctx, tx, VerifiedMembersParams{OrganizationID: tenantID, UserIds: ids})
	if err == nil && len(found) != len(ids) {
		return invalid("recipients", "every recipient must be a member of the organization with a verified email")
	}
	return err
}

// sealTarget validates the URL of a Slack or webhook channel and seals it.
func (s *Service) sealTarget(ctx context.Context, channelType, target string) (channelTarget, error) {
	if channelType == channelSlack && !isSlackURL(s.sender.slackOrigin(), target) {
		return channelTarget{}, invalid("url", "use an incoming webhook URL, "+slackOrigin+"/services/...")
	}
	if channelType == channelWebhook {
		err := egress.CheckURL(ctx, s.sender.policy(channelType), target, s.sender.cfg.AllowPrivate)
		switch {
		case errors.Is(err, egress.ErrRefused):
			return channelTarget{}, invalid("url", "the address is not allowed: use a public address")
		case err != nil:
			return channelTarget{}, invalid("url", "enter an https URL, without credentials, of a host that resolves")
		}
	}
	u, err := url.Parse(target)
	if err != nil {
		return channelTarget{}, invalid("url", "not a URL")
	}
	sealed, err := secretbox.Encrypt(target, s.sender.cfg.AuthSecret)
	if err != nil {
		return channelTarget{}, fmt.Errorf("seal channel URL: %w", err)
	}
	return channelTarget{sealed: &sealed, hint: urlHint(u.Host, target)}, nil
}

// newSigningSecret returns a new secret of a webhook and its sealed form.
func (s *Service) newSigningSecret() (string, *string, error) {
	key := make([]byte, signingKeySize)
	if _, err := rand.Read(key); err != nil {
		return "", nil, fmt.Errorf("random signing secret: %w", err)
	}
	secret := secretPrefix + base64.StdEncoding.EncodeToString(key)
	sealed, err := secretbox.Encrypt(secret, s.sender.cfg.AuthSecret)
	if err != nil {
		return "", nil, fmt.Errorf("seal signing secret: %w", err)
	}
	return secret, &sealed, nil
}

// admitChannel is VALIDATION when the project has all the channels it may. The lock makes concurrent creators count one
// after the other.
func admitChannel(ctx context.Context, tx db.TenantTx, tenantID, projectID string) error {
	if err := holdLimit(ctx, tx, "alert_channels:"+projectID); err != nil {
		return err
	}
	used, err := tallyChannels(ctx, tx, CountChannelsParams{TenantID: tenantID, ProjectID: projectID})
	if err == nil && used >= maxChannels {
		return invalid("name", fmt.Sprintf("a project has at most %d alert channels", maxChannels))
	}
	return err
}

// UpdateChannel changes the name and the destination of a channel.
func (s *Service) UpdateChannel(ctx context.Context, c tenant.Context, projectID, id string, p ChannelPatch) (Channel, error) {
	before, err := s.GetChannel(ctx, c, projectID, id)
	if err != nil {
		return Channel{}, err
	}
	next, err := s.patched(ctx, before.Type, p)
	if err != nil {
		return Channel{}, err
	}
	var secrets []audit.Secret
	if p.URL != nil {
		secrets = []audit.Secret{audit.SecretReplaced(urlSecret)}
	}
	return s.rewrite(ctx, c, projectID, id, audit.Event{Action: audit.AlertChannelUpdated, Secrets: secrets}, func(ctx context.Context, tx db.TenantTx, row AlertChannel) (UpdateChannelParams, error) {
		if p.Recipients != nil {
			if err := requireRecipients(ctx, tx, c.TenantID, next.Recipients); err != nil {
				return UpdateChannelParams{}, err
			}
		}
		return next.over(row), nil
	})
}

// rewrite holds a channel, stores what change makes of it and returns it as it reads after. The trail gets the action
// and secrets of did, with the fields that changed.
func (s *Service) rewrite(ctx context.Context, c tenant.Context, projectID, id string, did audit.Event,
	change func(context.Context, db.TenantTx, AlertChannel) (UpdateChannelParams, error),
) (out Channel, err error) {
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return out, err
	}
	err = projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		row, err := holdChannel(ctx, tx, LockChannelParams{TenantID: c.TenantID, ProjectID: projectID, ID: id})
		if err != nil {
			return err
		}
		before, err := s.channel(ctx, tx, c.TenantID, projectID, id)
		if err != nil {
			return err
		}
		next, err := change(ctx, tx, row)
		if err != nil {
			return err
		}
		if err := changeChannel(ctx, tx, next); err != nil {
			return err
		}
		if out, err = s.channel(ctx, tx, c.TenantID, projectID, id); err != nil {
			return err
		}
		e := channelEvent(did.Action, out)
		e.Before, e.After, e.Secrets = channelFields(before), channelFields(out), did.Secrets
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// preparedPatch is a validated change of a channel.
type preparedPatch struct {
	Name       *string
	Recipients []string
	target     *channelTarget
}

// patched validates a change of a channel of the type. It may look a name up, so it runs outside a transaction.
func (s *Service) patched(ctx context.Context, channelType string, p ChannelPatch) (preparedPatch, error) {
	var out preparedPatch
	if p.Name != nil {
		name, err := names.Trim(*p.Name, maxNameLength)
		if err != nil {
			return out, err
		}
		out.Name = &name
	}
	if p.Recipients != nil {
		if channelType != channelEmail {
			return out, invalid("recipients", "only an email channel takes recipients")
		}
		if err := s.requireMail(); err != nil {
			return out, err
		}
		out.Recipients = distinct(p.Recipients)
		if err := checkRecipients(out.Recipients); err != nil {
			return out, err
		}
	}
	if p.URL == nil {
		return out, nil
	}
	if channelType == channelEmail {
		return out, invalid("url", "an email channel takes no URL")
	}
	target, err := s.sealTarget(ctx, channelType, *p.URL)
	out.target = &target
	return out, err
}

// over is the stored channel after the change.
func (p preparedPatch) over(row AlertChannel) UpdateChannelParams {
	next := UpdateChannelParams{
		TenantID: row.TenantID, ProjectID: row.ProjectID, ID: row.ID, Name: row.Name, Recipients: row.Recipients,
		TargetSealed: row.TargetSealed, TargetHint: row.TargetHint, SigningSealed: row.SigningSealed,
	}
	if p.Name != nil {
		next.Name = *p.Name
	}
	if p.Recipients != nil {
		next.Recipients = p.Recipients
	}
	if p.target != nil {
		next.TargetSealed, next.TargetHint = p.target.sealed, p.target.hint
	}
	return next
}

// DeleteChannel removes a channel, from its rules too, with its deliveries.
func (s *Service) DeleteChannel(ctx context.Context, c tenant.Context, projectID, id string) error {
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return err
	}
	return projectscope.Run(ctx, s.pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		before, err := s.channel(ctx, tx, c.TenantID, projectID, id)
		if err != nil {
			return err
		}
		if err := dropChannel(ctx, tx, DeleteChannelParams{TenantID: c.TenantID, ProjectID: projectID, ID: id}); err != nil {
			return err
		}
		e := channelEvent(audit.AlertChannelDeleted, before)
		e.Before = channelFields(before)
		return rec.Record(ctx, tx, e)
	})
}

// RotateSecret gives a webhook a new signing secret; the old one signs nothing more.
func (s *Service) RotateSecret(ctx context.Context, c tenant.Context, projectID, id string) (Channel, string, error) {
	secret, sealed, err := s.newSigningSecret()
	if err != nil {
		return Channel{}, "", err
	}
	did := audit.Event{Action: audit.AlertChannelSecretRotated, Secrets: []audit.Secret{audit.SecretReplaced(signingSecret)}}
	out, err := s.rewrite(ctx, c, projectID, id, did, func(_ context.Context, _ db.TenantTx, row AlertChannel) (UpdateChannelParams, error) {
		if row.Type != channelWebhook {
			return UpdateChannelParams{}, invalid("channelId", "only a webhook channel has a signing secret")
		}
		next := preparedPatch{}.over(row)
		next.SigningSealed = sealed
		return next, nil
	})
	if err != nil {
		return Channel{}, "", err
	}
	return out, secret, nil
}

// TestResult is what sending a test message gave. Status is nil when there was no HTTP answer.
type TestResult struct {
	OK     bool
	Status *int32
	Reason string
}

// TestChannel sends a test message on a channel now, outside any transaction, and records it as a delivery. It takes a
// unit of the daily limit of the organization.
func (s *Service) TestChannel(ctx context.Context, c tenant.Context, projectID, id string) (TestResult, error) {
	var row Channel
	var project string
	var emails []string
	err := projectscope.Run(ctx, s.pool, c, projectID, true, func(ctx context.Context, tx db.TenantTx) (err error) {
		if row, err = s.channel(ctx, tx, c.TenantID, projectID, id); err != nil {
			return err
		}
		if project, err = readProjectName(ctx, tx, ProjectNameParams{TenantID: c.TenantID, ID: projectID}); err != nil {
			return err
		}
		emails, err = recipientEmails(ctx, tx, row.AlertChannel)
		return err
	})
	if err != nil {
		return TestResult{}, err
	}
	if row.Type == channelEmail {
		if err := s.requireMail(); err != nil {
			return TestResult{}, err
		}
	}
	taken, err := s.meter.ConsumeDaily(ctx, c.TenantID, limits.AlertTestsPerDay, s.now())
	if err != nil {
		return TestResult{}, err
	}
	if !taken {
		return TestResult{}, apierr.New(apierr.RateLimited, testLimitReached)
	}
	message := Message{
		Type: messageTypes[eventTest], ID: uuid.NewString(), OccurredAt: wire.ISO(s.now()),
		Organization: MessageRef{ID: c.TenantID}, Project: MessageRef{ID: projectID, Name: project},
		URL: s.baseURL + "/projects/" + projectID,
	}
	tried := s.sender.send(ctx, row.AlertChannel, emails, message)
	if err := s.recordTest(context.WithoutCancel(ctx), c, row.AlertChannel, message, tried); err != nil {
		return TestResult{}, err
	}
	return TestResult{OK: tried.sent, Status: statusOf(tried), Reason: tried.reason}, nil
}

// recordTest stores the test message as a finished delivery, unless the channel was deleted meanwhile.
func (s *Service) recordTest(ctx context.Context, c tenant.Context, channel AlertChannel, m Message, tried attempt) error {
	payload, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("encode test message: %w", err)
	}
	status := deliveryFailed
	var sentAt *time.Time
	if tried.sent {
		status, sentAt = deliverySent, new(s.now())
	}
	return projectscope.Run(ctx, s.pool, c, channel.ProjectID, false, func(ctx context.Context, tx db.TenantTx) error {
		held, err := keepChannels(ctx, tx, HoldChannelsParams{TenantID: c.TenantID, ProjectID: channel.ProjectID, Ids: []string{channel.ID}})
		if err != nil || len(held) == 0 {
			return err
		}
		return addDelivery(ctx, tx, InsertDeliveryParams{
			ID: m.ID, TenantID: c.TenantID, ProjectID: channel.ProjectID, ChannelID: channel.ID, Event: eventTest,
			Payload: payload, Status: status, Attempts: 1, LastStatus: statusOf(tried), LastReason: tried.reason, SentAt: sentAt,
		})
	})
}

// statusOf is the HTTP status of an attempt, nil when it had none.
func statusOf(a attempt) *int32 {
	if a.status == 0 {
		return nil
	}
	return new(wire.Int32(a.status))
}

// recipientEmails is the addresses an email channel writes to now: its recipients that are still members with a
// verified email. Other channels have none.
func recipientEmails(ctx context.Context, tx db.TenantTx, c AlertChannel) ([]string, error) {
	if c.Type != channelEmail {
		return nil, nil
	}
	rows, err := queryVerifiedMembers(ctx, tx, VerifiedMembersParams{OrganizationID: c.TenantID, UserIds: c.Recipients})
	return slicesx.Map(rows, func(r VerifiedMembersRow) string { return r.Email }), err
}
