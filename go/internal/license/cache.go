package license

import (
	"context"
	"time"
)

// verifiedCert is a cert as stored, and the payload it verified to (nil when it did not): the signature is checked
// once per cert.
type verifiedCert struct {
	raw        *string
	instanceID string
	payload    *Payload
}

// cachedLicense is the snapshot the hot path keeps per node.
type cachedLicense struct {
	at       time.Time
	snapshot Snapshot
	payload  *Payload
}

// dropLicenseCache forgets the cached status of this node, so the next read goes to the database (after a local
// write).
func (s *Service) dropLicenseCache() {
	s.mu.Lock()
	s.cached = nil
	s.mu.Unlock()
}

// payloadOf is the payload of the stored cert, verifying the signature only when the cert or the instance changed.
func (s *Service) payloadOf(snap Snapshot) *Payload {
	var raw *string
	if snap.License != nil {
		raw = &snap.License.CertRaw
	}
	s.mu.Lock()
	v := s.verified
	s.mu.Unlock()
	if v != nil && sameRaw(v.raw, raw) && v.instanceID == snap.Instance.ID {
		return v.payload
	}
	payload := s.verifiedPayload(snap)
	s.mu.Lock()
	s.verified = &verifiedCert{raw: raw, instanceID: snap.Instance.ID, payload: payload}
	s.mu.Unlock()
	return payload
}

func sameRaw(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// licenseCert is the license status and verified cert payload for the hot path.
type licenseCert struct {
	status  Status
	payload *Payload
	// maxSeenNow is the highest clock reading this instance saw (epoch seconds): the state of an org cert uses it too.
	maxSeenNow int64
}

// getLicenseCert reads the license status and the verified cert payload for the hot path: kept in memory per node
// and read again from the database at most every CTXFLOW_LICENSE_CACHE_SECONDS (60). The signature is verified again
// only when the stored cert changes; the state is recomputed from exp and the clock on every call, so it moves to
// grace and expired without a read. The payload is nil without a valid cert. Each read from the database may start
// the renewal of the cert in the background; there is no scheduled renewal.
func (s *Service) getLicenseCert(ctx context.Context) (licenseCert, error) {
	s.mu.Lock()
	c := s.cached
	s.mu.Unlock()
	if c == nil || s.now().Sub(c.at) >= s.cfg.CacheTTL {
		snap, err := s.readSnapshot(ctx)
		if err != nil {
			return licenseCert{}, err
		}
		c = &cachedLicense{at: s.now(), snapshot: snap, payload: s.payloadOf(snap)}
		s.mu.Lock()
		s.cached = c
		s.mu.Unlock()
		s.syncInBackground(ctx, snap, c.payload)
	}
	return licenseCert{
		status:     s.statusOf(c.snapshot, c.payload),
		payload:    c.payload,
		maxSeenNow: c.snapshot.Instance.MaxSeenNow,
	}, nil
}

// LicenseStatus is the license status of this instance (see getLicenseCert).
func (s *Service) LicenseStatus(ctx context.Context) (Status, error) {
	c, err := s.getLicenseCert(ctx)
	return c.status, err
}

// BuyURL is the purchase form of the hub for this instance. It carries the instance id and, when the public
// URL of the instance (CTXFLOW_BASE_URL) is https, its origin as instance_url.
func (s *Service) BuyURL(instanceID string) *string {
	q, _ := instanceQuery(instanceID, s.cfg.BaseURL)
	link := withoutUserinfo(s.cfg.hub()) + "/buy?" + q.Encode()
	return &link
}

// AccountURL is the account page of the hub, where the buyer manages licenses.
func (s *Service) AccountURL() *string {
	link := withoutUserinfo(s.cfg.hub()) + "/"
	return &link
}

// OrgBuyURL is the quick purchase page for one organization. It is nil when the public URL of the instance
// (CTXFLOW_BASE_URL) is not https: the hub accepts only an https URL there.
func (s *Service) OrgBuyURL(instanceID, orgID string) *string {
	q, https := instanceQuery(instanceID, s.cfg.BaseURL)
	if !https {
		return nil
	}
	q.Set("org_id", orgID)
	link := withoutUserinfo(s.cfg.hub()) + "/buy/org?" + q.Encode()
	return &link
}
