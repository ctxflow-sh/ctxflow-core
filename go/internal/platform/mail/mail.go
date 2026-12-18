// Package mail sends the plain-text emails of the auth flows: by SMTP, or into the server log for a
// local trial. It mirrors server/mail of the TypeScript core.
package mail

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	netmail "net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	gomail "github.com/wneessen/go-mail"
)

// Config is the mail configuration of the process.
type Config struct {
	// Transport is "log" (links go to the server log), or empty for SMTP when SMTPURL is set.
	Transport string `env:"CTXFLOW_MAIL_TRANSPORT"`
	// SMTPURL is smtps:// or smtp:// (STARTTLS), with optional credentials.
	SMTPURL string `env:"CTXFLOW_SMTP_URL"`
	// From is the sender: "addr@host" or "Name <addr@host>".
	From string `env:"CTXFLOW_MAIL_FROM"`
	// AllowPlaintext ("1") lets SMTP run without TLS, for a local relay.
	AllowPlaintext string `env:"CTXFLOW_SMTP_ALLOW_PLAINTEXT"`
}

// Message is a plain email.
type Message struct {
	To      string
	Subject string
	Text    string
}

type mode int

const (
	modeNone mode = iota
	modeSMTP
	modeLog
)

const sendTimeout = 30 * time.Second

// Mailer sends messages through the configured transport.
type Mailer struct {
	mode  mode
	cfg   Config
	smtp  *url.URL
	log   *slog.Logger
	local bool
}

// New validates cfg and returns a Mailer. A Mailer with no transport is valid: Configured is false
// and Send fails.
func New(cfg Config, log *slog.Logger) (*Mailer, error) {
	m := &Mailer{cfg: cfg, log: log, local: cfg.AllowPlaintext == "1"}
	switch cfg.Transport {
	case "":
	case "log":
		m.mode = modeLog
		return m, nil
	case "cloudflare":
		return nil, errors.New("CTXFLOW_MAIL_TRANSPORT=cloudflare only works on Workers")
	default:
		return nil, fmt.Errorf(`CTXFLOW_MAIL_TRANSPORT must be "log", "cloudflare" or unset, got %q`, cfg.Transport)
	}
	if cfg.SMTPURL == "" {
		return m, nil
	}
	if err := m.checkFrom("CTXFLOW_SMTP_URL (e.g. ctxflow@example.com)"); err != nil {
		return nil, err
	}
	u, err := url.Parse(cfg.SMTPURL)
	if err != nil || (u.Scheme != "smtp" && u.Scheme != "smtps") || u.Hostname() == "" {
		return nil, errors.New("CTXFLOW_SMTP_URL must start with smtps:// or smtp://")
	}
	if !m.local && weakTLS(u.Query()) {
		return nil, errors.New("CTXFLOW_SMTP_URL turns TLS off (ignoreTLS, requireTLS=false, secure=false or rejectUnauthorized=false); set CTXFLOW_SMTP_ALLOW_PLAINTEXT=1 to allow it")
	}
	m.smtp, m.mode = u, modeSMTP
	return m, nil
}

// weakTLS reports whether the query of an SMTP URL switches TLS off.
func weakTLS(q url.Values) bool {
	off := func(name string) bool {
		v := strings.ToLower(q.Get(name))
		return v == "0" || v == "false"
	}
	on := func(name string) bool {
		v := strings.ToLower(q.Get(name))
		return v == "1" || v == "true"
	}
	if on("ignoreTLS") || off("requireTLS") || off("secure") {
		return true
	}
	for k := range q {
		if strings.Contains(strings.ToLower(k), "reject") && off(k) {
			return true
		}
	}
	return false
}

// checkFrom fails unless CTXFLOW_MAIL_FROM is a single valid address.
func (m *Mailer) checkFrom(why string) error {
	if m.cfg.From == "" {
		return fmt.Errorf("CTXFLOW_MAIL_FROM is required with %s", why)
	}
	if _, err := netmail.ParseAddress(m.cfg.From); err != nil {
		return errors.New(`CTXFLOW_MAIL_FROM must be one address: "addr@host" or "Name <addr@host>"`)
	}
	return nil
}

// Configured reports whether a transport is set: false means Send cannot send.
func (m *Mailer) Configured() bool { return m.mode != modeNone }

// Check fails when mail is required and not configured, and warns about the risky transports.
func (m *Mailer) Check(required bool) error {
	if m.mode == modeNone && required {
		return errors.New("no mail configured, and sign-in by email link (CTXFLOW_AUTH_METHODS=magic-link) needs it to send the links: " +
			"set CTXFLOW_SMTP_URL and CTXFLOW_MAIL_FROM, or CTXFLOW_MAIL_TRANSPORT=log for a local trial (links are written to the server log)")
	}
	if m.mode == modeSMTP && m.local {
		m.log.Warn("mail: CTXFLOW_SMTP_ALLOW_PLAINTEXT=1. SMTP may run without TLS; use it only for a local relay.")
	}
	if m.mode == modeLog {
		m.log.Warn("mail: CTXFLOW_MAIL_TRANSPORT=log. Sign-in and invitation links are written to the server log; anyone with log access can sign in. Use SMTP in production.")
	}
	return nil
}

// Send delivers msg. Only the log transport writes the message (and its link) to the log.
func (m *Mailer) Send(ctx context.Context, msg Message) error {
	switch m.mode {
	case modeLog:
		m.log.Info(fmt.Sprintf("mail: to %s: %s\n%s", msg.To, msg.Subject, msg.Text))
		return nil
	case modeSMTP:
		return m.sendSMTP(ctx, msg)
	default:
		return errors.New("no mail transport is configured")
	}
}

func (m *Mailer) sendSMTP(ctx context.Context, msg Message) error {
	client, err := m.client()
	if err != nil {
		return err
	}
	out := gomail.NewMsg()
	if err := out.From(m.cfg.From); err != nil {
		return fmt.Errorf("mail from: %w", err)
	}
	if err := out.To(msg.To); err != nil {
		return fmt.Errorf("mail to: %w", err)
	}
	out.Subject(msg.Subject)
	out.SetBodyString(gomail.TypeTextPlain, msg.Text)
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if err := client.DialAndSendWithContext(ctx, out); err != nil {
		return fmt.Errorf("send mail: %w", err)
	}
	return nil
}

// client builds the SMTP client of the URL: smtps:// is TLS from the start, smtp:// upgrades with
// STARTTLS unless plaintext is allowed.
func (m *Mailer) client() (*gomail.Client, error) {
	u := m.smtp
	opts := []gomail.Option{}
	secure := u.Scheme == "smtps"
	switch {
	case secure:
		opts = append(opts, gomail.WithSSL())
	case m.local && strings.EqualFold(u.Query().Get("ignoreTLS"), "true"):
		opts = append(opts, gomail.WithTLSPolicy(gomail.NoTLS))
	case m.local:
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSOpportunistic))
	default:
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	}
	port := 587
	if secure {
		port = 465
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, fmt.Errorf("CTXFLOW_SMTP_URL port: %w", err)
		}
		port = n
	}
	opts = append(opts, gomail.WithPort(port))
	if user := u.User; user != nil {
		pass, _ := user.Password()
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover), gomail.WithUsername(user.Username()), gomail.WithPassword(pass))
	}
	return gomail.NewClient(u.Hostname(), opts...)
}
