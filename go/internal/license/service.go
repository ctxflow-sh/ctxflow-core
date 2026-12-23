package license

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// Config is what the license service is built with.
type Config struct {
	// TrustedIPHeader names the header that carries the client address (CTXFLOW_TRUSTED_IP_HEADER).
	TrustedIPHeader string
	// Key is the license key of the environment (CTXFLOW_LICENSE_KEY); empty when none.
	Key string
	// ServerURL is the license server (CTXFLOW_LICENSE_SERVER_URL); empty means no license server: online activation and renewal are not configured.
	ServerURL string
	// Cert is the raw cert text of CTXFLOW_LICENSE_CERT; empty when none.
	Cert string
	// CacheTTL is how long a node keeps the license status before it reads the database again.
	CacheTTL time.Duration
	// EntitlementsCacheTTL is how long a node keeps the cert of an organization.
	EntitlementsCacheTTL time.Duration
	// AuthSecret (CTXFLOW_AUTH_SECRET) seals the renewal token; empty stores it as it is.
	AuthSecret string
	// BaseURL is the public URL of the app (CTXFLOW_BASE_URL): its host tells the license server the domain.
	BaseURL string
	// Version is the version of this build.
	Version string
	// Limits are the limits the configuration sets.
	Limits limits.Configured
	// Keyring is the set of public keys that certs verify against.
	Keyring Keyring
	// InstanceAdmins are the emails of the instance administrators (CTXFLOW_INSTANCE_ADMINS).
	InstanceAdmins map[string]bool
}

// keyConfigured is true when the environment has a license key.
func (c Config) keyConfigured() bool { return strings.TrimSpace(c.Key) != "" }

// envConfigured is true when the environment names a license source: a license key or an explicit server URL.
func (c Config) envConfigured() bool {
	return c.keyConfigured() || strings.TrimSpace(c.ServerURL) != ""
}

// syncStale is how long a started sync blocks a new one on this node, in case it never settled.
const syncStale = 60 * time.Second

// maxCachedOrgs is the most organizations a node keeps; past it the oldest entries are evicted.
const maxCachedOrgs = 5000

// syncTimeout is how long a background sync may run.
const syncTimeout = 5 * time.Minute

// Service holds the use cases of the license module.
type Service struct {
	pool   *db.Pool
	cfg    Config
	log    *slog.Logger
	client *client
	now    func() time.Time
	bg     *background.Group

	mu       sync.Mutex
	cached   *cachedLicense
	verified *verifiedCert
	orgs     map[string]*orgEntry
	syncAt   time.Time
}

// NewService returns a Service that works on pool. The activation and the renewal that run after a request go through
// bg, so shutdown can wait for them.
func NewService(pool *db.Pool, cfg Config, log *slog.Logger, bg *background.Group) *Service {
	return &Service{
		pool: pool, cfg: cfg, log: log, client: newClient(cfg.ServerURL, log), now: time.Now, bg: bg,
		orgs: map[string]*orgEntry{},
	}
}

func (s *Service) nowSeconds() int64 { return s.now().Unix() }

// newInstanceID is `inst_` and 32 hex characters.
func newInstanceID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random instance id: %w", err)
	}
	return "inst_" + hex.EncodeToString(b), nil
}

// unscoped runs fn in a transaction on the tables outside the tenant scope.
func (s *Service) unscoped(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, fn)
}

// touch returns the instance row, creating it if it does not exist yet, and raises the clock reading.
func (s *Service) touch(ctx context.Context) (rec InstanceRecord, err error) {
	id, err := newInstanceID()
	if err != nil {
		return InstanceRecord{}, err
	}
	err = s.unscoped(ctx, func(ctx context.Context, tx db.Unscoped) error {
		rec, err = touchInstance(ctx, tx, id, s.nowSeconds())
		return err
	})
	return rec, err
}

// loadSnapshot reads (and touches) the instance row and the stored license.
func (s *Service) loadSnapshot(ctx context.Context) (snap Snapshot, err error) {
	id, err := newInstanceID()
	if err != nil {
		return Snapshot{}, err
	}
	err = s.unscoped(ctx, func(ctx context.Context, tx db.Unscoped) error {
		if snap.Instance, err = touchInstance(ctx, tx, id, s.nowSeconds()); err != nil {
			return err
		}
		return s.readLicense(ctx, tx, &snap)
	})
	return snap, err
}

// readLicense fills the stored cert of snap.
func (s *Service) readLicense(ctx context.Context, tx db.Unscoped, snap *Snapshot) error {
	rec, found, err := findInstanceLicense(ctx, tx)
	if err != nil {
		return err
	}
	if found {
		snap.License = &rec
	}
	return nil
}

// readSnapshot reads the license state for the hot path. With a license source in the environment, or a stored cert,
// it is loadSnapshot (the clock reading is raised). With neither it only reads: it creates no row and writes nothing,
// and an instance that never stored a license has the empty snapshot.
func (s *Service) readSnapshot(ctx context.Context) (Snapshot, error) {
	if s.cfg.envConfigured() {
		return s.loadSnapshot(ctx)
	}
	var snap Snapshot
	var stored bool
	err := db.WithoutTenant(ctx, s.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) error {
		rec, found, err := findInstanceLicense(ctx, tx)
		if err != nil {
			return err
		}
		stored = found
		if found {
			snap.License = &rec
			return nil
		}
		inst, exists, err := findInstance(ctx, tx)
		if exists {
			snap.Instance = inst
		}
		return err
	})
	if err != nil {
		return Snapshot{}, err
	}
	if stored {
		return s.loadSnapshot(ctx)
	}
	return snap, nil
}

// verifiedPayload verifies the stored cert of a snapshot; nil when there is none or it does not verify.
func (s *Service) verifiedPayload(snap Snapshot) *Payload {
	if snap.License == nil {
		return nil
	}
	p, reason := VerifyCert(snap.License.CertRaw, s.cfg.Keyring, VerifyContext{InstanceID: snap.Instance.ID, Scope: ScopeInstance})
	if reason != "" {
		return nil
	}
	return &p
}

func (s *Service) statusOf(snap Snapshot, payload *Payload) Status {
	return StatusOf(snap, payload, s.nowSeconds(), s.cfg.keyConfigured())
}

// readLicenseStatus is the license status of this instance: the stored cert is verified on every read (the cache is
// the hot path).
func (s *Service) readLicenseStatus(ctx context.Context) (Status, error) {
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		return Status{}, err
	}
	return s.statusOf(snap, s.verifiedPayload(snap)), nil
}

// InitializeInstance creates the instance row if it does not exist yet (an admin looking at the page creates it) and
// returns the fresh status.
func (s *Service) InitializeInstance(ctx context.Context) (Status, error) {
	if _, err := s.touch(ctx); err != nil {
		return Status{}, err
	}
	s.dropLicenseCache()
	return s.LicenseStatus(ctx)
}

// sealToken encrypts a renewal token with the app secret; it is stored as it is when there is none.
func (s *Service) sealToken(token string) (string, error) {
	if s.cfg.AuthSecret == "" {
		return token, nil
	}
	return secretbox.Encrypt(token, s.cfg.AuthSecret)
}

// renewalTokenOf is the renewal token of a stored license, decrypted. False when there is none or it cannot be
// decrypted (the app secret changed): the instance then activates again with its key, or falls through grace by time.
func (s *Service) renewalTokenOf(snap Snapshot) (string, bool) {
	if snap.License == nil || snap.License.RenewalToken == nil {
		return "", false
	}
	stored := *snap.License.RenewalToken
	if s.cfg.AuthSecret == "" {
		return stored, true
	}
	return secretbox.Decrypt(stored, s.cfg.AuthSecret)
}

// grantWrite is a cert received from the license server, stored together with its renewal token.
type grantInput struct {
	renewalToken string
	leaseOwner   string
	skewSeconds  *int32
}

// installResult is the outcome of installCert: the new status, or the reason it was refused.
type installResult struct {
	status Status
	reason Reason // empty on success
}

// installCert verifies a cert and stores it as the license of the instance. A cert with an iat older than the stored
// one of the same license is refused (older_cert), so a cert from before a plan downgrade cannot be pasted back. An
// invalid cert changes nothing. With a grant (a cert from the license server) the renewal token is stored too, the
// renewal clock restarts, and the write is guarded by the lease owner (lease_lost when another node took it).
func (s *Service) installCert(ctx context.Context, raw string, g *grantInput) (installResult, error) {
	inst, err := s.touch(ctx)
	if err != nil {
		return installResult{}, err
	}
	payload, reason := VerifyCert(raw, s.cfg.Keyring, VerifyContext{InstanceID: inst.ID, Scope: ScopeInstance})
	if reason != "" {
		return installResult{reason: reason}, nil
	}
	write := certWrite{raw: raw, licenseID: payload.LicenseID, iat: payload.Iat}
	if g != nil {
		if write.storedToken, err = s.sealToken(g.renewalToken); err != nil {
			return installResult{}, err
		}
		write.grant = &grantWrite{leaseOwner: g.leaseOwner, skewSeconds: g.skewSeconds}
	}
	var outcome storeResult
	err = s.unscoped(ctx, func(ctx context.Context, tx db.Unscoped) error {
		outcome, err = storeInstanceCert(ctx, tx, write)
		return err
	})
	if err != nil {
		return installResult{}, err
	}
	switch outcome {
	case storedOlder:
		return installResult{reason: OlderCert}, nil
	case storedLeaseLost:
		return installResult{reason: LeaseLost}, nil
	case stored:
		// Installed: the status is read below.
	}
	status, err := s.readLicenseStatus(ctx)
	return installResult{status: status}, err
}

// InstallEnvCert installs the cert of CTXFLOW_LICENSE_CERT, once at start. An invalid or older cert is logged and
// ignored: the instance keeps what it had, it never fails to start.
func (s *Service) InstallEnvCert(ctx context.Context) {
	raw := strings.TrimSpace(s.cfg.Cert)
	if raw == "" {
		return
	}
	result, err := s.installCert(ctx, raw, nil)
	switch {
	case err != nil:
		s.log.Error("license.env_cert_failed", "error", err.Error())
	case result.reason != "":
		s.log.Warn("license.env_cert_rejected", "reason", string(result.reason))
	}
}

// withLease runs fn while holding the lease on the license server calls, or reports held=false when another node
// holds it. Nothing here runs inside a transaction: the HTTP call must not sit in one. fn gets the owner token; the
// writes it makes must be guarded by it. The instance row must exist.
func withLease[T any](ctx context.Context, s *Service, fn func(owner string) (T, error)) (value T, held bool, err error) {
	owner, err := newInstanceID()
	if err != nil {
		return value, false, err
	}
	err = s.unscoped(ctx, func(ctx context.Context, tx db.Unscoped) error {
		held, err = takeLease(ctx, tx, owner)
		return err
	})
	if err != nil || !held {
		return value, false, err
	}
	defer func() {
		// A failed release only means the lease runs out by its deadline.
		release := context.WithoutCancel(ctx)
		if rerr := s.unscoped(release, func(ctx context.Context, tx db.Unscoped) error { return dropLease(ctx, tx, owner) }); rerr != nil {
			s.log.Error("license.lease_release_failed", "error", rerr.Error())
		}
	}()
	value, err = fn(owner)
	return value, true, err
}

// leased runs fn under the lease on the license server calls, with the instance id; the result is Busy when another
// node holds the lease.
func (s *Service) leased(ctx context.Context, fn func(owner, instanceID string) (lifecycle, error)) (lifecycle, error) {
	inst, err := s.touch(ctx)
	if err != nil {
		return lifecycle{}, err
	}
	out, held, err := withLease(ctx, s, func(owner string) (lifecycle, error) { return fn(owner, inst.ID) })
	if err != nil {
		return lifecycle{}, err
	}
	if !held {
		return failed(Busy), nil
	}
	return out, nil
}

// InstallInstanceCert stores a cert pasted by an instance admin, under the lease so it cannot land between a
// renewal's call and its write. It returns the refusal as a domain error.
func (s *Service) InstallInstanceCert(ctx context.Context, raw string) (Status, error) {
	if _, err := s.touch(ctx); err != nil {
		return Status{}, err
	}
	result, held, err := withLease(ctx, s, func(string) (installResult, error) { return s.installCert(ctx, raw, nil) })
	if err != nil {
		return Status{}, err
	}
	if !held {
		return Status{}, FailureError(Busy, callFailed)
	}
	s.dropLicenseCache()
	if result.reason != "" {
		return Status{}, FailureError(result.reason, certRejected)
	}
	return result.status, nil
}

// errOlderOrgCert rolls the org cert write back.
var errOlderOrgCert = errors.New("license: older org cert")

// InstallOrgCert verifies an org cert (raw JSON text) and stores it as the license of the org it names. It must
// verify, have scope org, be bound to this instance, and name an org that exists; with expectOrgID it must name
// exactly that org. An iat older than the highest one seen for the license is refused (older_cert), atomically with
// the write, and so is one older than the cert the org already holds. The signature is the only authentication a
// caller needs, so nothing is written before it verifies: the instance id is read, not created.
func (s *Service) InstallOrgCert(ctx context.Context, raw, expectOrgID string) (string, error) {
	var instanceID string
	var known bool
	err := db.WithoutTenant(ctx, s.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) error {
		inst, found, err := findInstance(ctx, tx)
		instanceID, known = inst.ID, found
		return err
	})
	if err != nil {
		return "", err
	}
	if !known {
		return "", FailureError(NotInitialized, certRejected)
	}
	payload, reason := VerifyCert(raw, s.cfg.Keyring, VerifyContext{InstanceID: instanceID, Scope: ScopeOrg, OrgID: expectOrgID})
	if reason != "" {
		return "", FailureError(reason, certRejected)
	}
	orgID := payload.OrgID
	var exists bool
	err = db.WithoutTenant(ctx, s.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		exists, err = orgExists(ctx, tx, orgID)
		return err
	})
	if err != nil {
		return "", err
	}
	if !exists {
		return "", FailureError(UnknownOrg, certRejected)
	}
	err = db.WithTenant(ctx, s.pool, orgID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		// The same high-water iat per license as the instance cert, and never older than the cert this org holds.
		seen, err := recordIat(ctx, tx, payload.LicenseID, payload.Iat)
		if err != nil || !seen {
			return orElse(err, errOlderOrgCert)
		}
		written, err := putOrgCert(ctx, tx, orgID, raw, payload.LicenseID, payload.Iat)
		if err != nil || !written {
			return orElse(err, errOlderOrgCert)
		}
		return nil
	})
	if errors.Is(err, errOlderOrgCert) {
		return "", FailureError(OlderCert, certRejected)
	}
	if err != nil {
		return "", err
	}
	s.dropOrgCert(orgID)
	return orgID, nil
}

func orElse(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

// RefreshOrgCert asks the license server for the cert of an organization and stores it. It is NOT_FOUND when the
// instance has no license source (nothing is written, the license server is not called); orgHasCert says whether the
// org already holds a cert.
func (s *Service) RefreshOrgCert(ctx context.Context, tenantID string, orgHasCert bool) (string, error) {
	configured, err := s.SourceConfigured(ctx, orgHasCert)
	if err != nil {
		return "", err
	}
	if !configured {
		return "", apierr.NewNotFound("")
	}
	inst, err := s.touch(ctx)
	if err != nil {
		return "", err
	}
	call := s.client.orgCert(ctx, inst.ID, tenantID)
	if call.reason != "" {
		return "", FailureError(call.reason, callFailed)
	}
	return s.InstallOrgCert(ctx, call.cert, tenantID)
}

// ---- Lifecycle: activation, renewal and the background sync.

// lifecycle is the outcome of an activation, a renewal or a sync. reason is empty on success; ran is false when
// nothing needed doing (the cert is fresh, or another node already did it).
type lifecycle struct {
	status Status
	ran    bool
	reason Reason
}

func failed(reason Reason) lifecycle { return lifecycle{reason: reason} }

// callFields is what the license server needs to know about this deployment, besides the credential.
func (s *Service) callFields(instanceID string) callFields {
	domain := "localhost"
	if u, err := url.Parse(s.cfg.BaseURL); err == nil && u.Host != "" {
		domain = u.Host
	}
	return callFields{InstanceID: instanceID, Domain: domain, Version: s.cfg.Version}
}

// store verifies and stores what the license server sent, under the lease.
func (s *Service) store(ctx context.Context, call serverCall, owner string) (lifecycle, error) {
	if call.reason != "" {
		return failed(call.reason), nil
	}
	result, err := s.installCert(ctx, call.grant.cert, &grantInput{
		renewalToken: call.grant.renewalToken, leaseOwner: owner, skewSeconds: call.grant.skewSeconds,
	})
	s.dropLicenseCache()
	if err != nil {
		return lifecycle{}, err
	}
	switch result.reason {
	case "":
		return lifecycle{status: result.status, ran: true}, nil
	case OlderCert, LeaseLost:
		return failed(result.reason), nil
	default:
		s.log.Warn("license.grant_rejected", "reason", string(result.reason))
		return failed(BadGrant), nil
	}
}

// credential is what an activation presents: a license key or the token of an activation link.
type credential struct {
	key             string
	activationToken string
}

// activateOptions are the conditions of an activation.
type activateOptions struct {
	// onlyIfNeeded activates only when the instance has no valid cert with a renewal token (the env key at start and
	// in the background sync). Without it the call is an explicit request.
	onlyIfNeeded bool
	// refuseReplace refuses (replace_required) when the instance already holds a license: the caller did not
	// confirm a replacement.
	refuseReplace bool
}

// activateLicense activates this instance with a key or an activation token. It is idempotent per (key, instance_id)
// at the license server. One node at a time (the lease): the others get busy. The need is checked again under the
// lease, so replicas that start together make one call.
func (s *Service) activateLicense(ctx context.Context, cred credential, opts activateOptions) (lifecycle, error) {
	return s.leased(ctx, func(owner, instanceID string) (lifecycle, error) {
		if skip, err := s.skipActivation(ctx, opts); err != nil || skip != nil {
			return ptrx.Or(skip), err
		}
		call := s.client.activate(ctx, activateRequest{Key: cred.key, ActivationToken: cred.activationToken, callFields: s.callFields(instanceID)})
		return s.store(ctx, call, owner)
	})
}

// skipActivation checks, under the lease, whether the activation is not needed or not confirmed; nil to go on.
func (s *Service) skipActivation(ctx context.Context, opts activateOptions) (*lifecycle, error) {
	if !opts.onlyIfNeeded && !opts.refuseReplace {
		return nil, nil
	}
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	status := s.statusOf(snap, s.verifiedPayload(snap))
	if opts.onlyIfNeeded {
		_, hasToken := s.renewalTokenOf(snap)
		if (status.State == Active || status.State == Grace) && hasToken {
			return &lifecycle{status: status}, nil
		}
	}
	if opts.refuseReplace && status.State != Unlicensed {
		refused := failed(ReplaceRequired)
		return &refused, nil
	}
	return nil, nil
}

// ActivateInstance activates on the request of an instance admin: with a key, or with an activation token when key
// is empty. An instance that already holds a license is refused (replace_required) unless replace confirms.
func (s *Service) ActivateInstance(ctx context.Context, key, activationToken string, replace bool) (Status, error) {
	out, err := s.activateLicense(ctx, credential{key: key, activationToken: activationToken}, activateOptions{refuseReplace: !replace})
	if err != nil {
		return Status{}, err
	}
	if out.reason != "" {
		return Status{}, FailureError(out.reason, callFailed)
	}
	return out.status, nil
}

func (s *Service) renewOnce(ctx context.Context, force bool) (lifecycle, error) {
	return s.leased(ctx, func(owner, instanceID string) (lifecycle, error) {
		snap, err := s.loadSnapshot(ctx)
		if err != nil {
			return lifecycle{}, err
		}
		token, ok := s.renewalTokenOf(snap)
		if !ok {
			return failed(NotActivated), nil
		}
		if !force && !RenewalDue(snap, s.now()) {
			return lifecycle{status: s.statusOf(snap, s.verifiedPayload(snap))}, nil
		}
		call := s.client.renew(ctx, renewRequest{RenewalToken: token, callFields: s.callFields(instanceID)})
		return s.store(ctx, call, owner)
	})
}

// renewLicense renews the cert with the stored renewal token. force is "Renew now"; without it (the background
// sync) it renews only when due. A failure keeps the cert and the token, and the sync tries again after an hour. A 410
// (cancelled) keeps the cert too: the state moves to grace and expired by time. Single-flight (lease).
func (s *Service) renewLicense(ctx context.Context, force bool) (lifecycle, error) {
	renewed, err := s.renewOnce(ctx, force)
	if err != nil {
		return lifecycle{}, err
	}
	key := strings.TrimSpace(s.cfg.Key)
	// The server no longer knows the token: the key gets a new pair (activation is idempotent).
	if renewed.reason == Unauthorized && key != "" {
		return s.activateLicense(ctx, credential{key: key}, activateOptions{})
	}
	return renewed, nil
}

// RenewInstance renews now, on the request of an instance admin.
func (s *Service) RenewInstance(ctx context.Context) (Status, error) {
	out, err := s.renewLicense(ctx, true)
	if err != nil {
		return Status{}, err
	}
	if out.reason != "" {
		return Status{}, FailureError(out.reason, callFailed)
	}
	return out.status, nil
}

func (s *Service) syncOnce(ctx context.Context) (lifecycle, error) {
	if key := strings.TrimSpace(s.cfg.Key); key != "" {
		activated, err := s.activateLicense(ctx, credential{key: key}, activateOptions{onlyIfNeeded: true})
		if err != nil || activated.reason != "" || activated.ran {
			return activated, err
		}
	}
	renewed, err := s.renewLicense(ctx, false)
	if err != nil {
		return lifecycle{}, err
	}
	if renewed.reason == NotActivated {
		status, err := s.readLicenseStatus(ctx)
		return lifecycle{status: status}, err
	}
	return renewed, nil
}

// syncLicense is one sync cycle: activate from the environment key when the instance has no valid cert with a
// renewal token, otherwise renew when due. A failed call closes the retry gate for an hour. It is started on demand
// by syncInBackground, never on a schedule.
func (s *Service) syncLicense(ctx context.Context) (lifecycle, error) {
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		return lifecycle{}, err
	}
	if RetryGateClosed(snap, s.now()) {
		return lifecycle{status: s.statusOf(snap, s.verifiedPayload(snap))}, nil
	}
	out, err := s.syncOnce(ctx)
	if err != nil {
		return lifecycle{}, err
	}
	// The retry gate is only for the background sync: a failed call waits an hour, explicit requests never do.
	if out.reason != "" && out.reason != Busy && out.reason != NotActivated {
		if err := s.unscoped(ctx, recordAttempt); err != nil {
			return lifecycle{}, err
		}
	}
	return out, nil
}

// StartEnvActivation starts the activation from CTXFLOW_LICENSE_KEY and returns at once: it never fails and never
// blocks startup. If the license server is down the background sync tries again an hour later.
func (s *Service) StartEnvActivation(ctx context.Context) {
	if !s.cfg.keyConfigured() {
		return
	}
	s.bg.Go(func() {
		ctx, cancel := s.bg.Detached(ctx, syncTimeout)
		defer cancel()
		out, err := s.activateLicense(ctx, credential{key: strings.TrimSpace(s.cfg.Key)}, activateOptions{onlyIfNeeded: true})
		switch {
		case err != nil:
			s.log.Error("license.env_activation_failed", "error", err.Error())
		case out.reason != "":
			s.log.Warn("license.env_activation_failed", "reason", string(out.reason))
		}
	})
}

// syncInBackground is the on-demand renewal. It is called when a request reads the license state from the database
// (at most once per cache window): if the cert is due for renewal, or CTXFLOW_LICENSE_KEY is set and the instance
// has no live cert, it starts syncLicense in the background. It never blocks or fails the request: errors are logged,
// the one-hour retry gate (instance.last_attempt_at) and the lease keep concurrent requests and nodes from calling
// the license server together, and a failure never deletes a valid cert.
func (s *Service) syncInBackground(ctx context.Context, snap Snapshot, payload *Payload) {
	now := s.now()
	s.mu.Lock()
	if now.Before(s.syncAt.Add(syncStale)) || RetryGateClosed(snap, now) || !SyncNeeded(snap, payload, s.cfg.keyConfigured(), now) {
		s.mu.Unlock()
		return
	}
	s.syncAt = now
	s.mu.Unlock()
	s.bg.Go(func() {
		ctx, cancel := s.bg.Detached(ctx, syncTimeout)
		defer cancel()
		defer func() {
			s.mu.Lock()
			s.syncAt = time.Time{}
			s.mu.Unlock()
		}()
		out, err := s.syncLicense(ctx)
		switch {
		case err != nil:
			s.log.Error("license.sync_failed", "error", err.Error())
		case out.reason != "" && out.reason != Busy:
			s.log.Warn("license.sync_failed", "reason", string(out.reason))
		}
	})
}

// defaultAccountServerURL is the public license server. It only builds the account link: calls to the license server
// still need CTXFLOW_LICENSE_SERVER_URL.
const defaultAccountServerURL = "https://license.ctxflow.sh"

// accountBase is the base of the account links: the configured license server without its user info, else the
// public one. A configured URL that does not parse gives the public one: the links reach the browser.
func accountBase(configured string) string {
	base, ok := withoutUserinfo(strings.TrimRight(strings.TrimSpace(configured), "/"))
	if base == "" || !ok {
		return defaultAccountServerURL
	}
	return base
}

// withoutUserinfo is raw without the user name and password of its URL, and false unless raw is an http or https URL
// with a host and no fragment (a password with an unescaped '#' or '?', or a URL with no scheme, would otherwise
// leave parts of the credentials in place). url.URL.Redacted keeps the user name, so it is not used.
func withoutUserinfo(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Opaque != "" || u.Fragment != "" {
		return "", false
	}
	u.User = nil
	return u.String(), true
}

// instanceOrigin is the origin (scheme and host) of the public URL of the app, and false unless it is an https URL with a host.
func instanceOrigin(baseURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", false
	}
	return "https://" + u.Host, true
}

// orgBuyURL is the quick purchase page of the license server for one organization of an instance. It is empty when
// the instance has no id or its public URL is not an https URL.
func orgBuyURL(base, instanceID, orgID, instanceBaseURL string) string {
	origin, ok := instanceOrigin(instanceBaseURL)
	if instanceID == "" || orgID == "" || !ok {
		return ""
	}
	q := url.Values{"instance_id": {instanceID}, "org_id": {orgID}, "instance_url": {origin}}
	return accountBase(base) + "/account/buy/org?" + q.Encode()
}
