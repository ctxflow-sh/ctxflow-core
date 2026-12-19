package harness

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/licensestub"
)

// TrustedKey is an entry of CTXFLOW_TEST_PUBLIC_KEYS: a public key the test build accepts for license certs.
type TrustedKey struct {
	Alg       string `json:"alg"`
	Kid       string `json:"kid"`
	PublicKey string `json:"publicKey"`
}

// CertKey is an Ed25519 key a test signs license certs with.
type CertKey struct {
	private ed25519.PrivateKey
	public  ed25519.PublicKey
}

// NewCertKey makes a key in memory.
func NewCertKey(t testing.TB) CertKey {
	t.Helper()
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("cert key: %v", err)
	}
	return CertKey{private: private, public: pub}
}

// Trusted is the entry that makes a server accept the certs of the key.
func (k CertKey) Trusted() TrustedKey {
	return TrustedKey{Alg: "Ed25519", Kid: licensestub.KeyIDOf(k.public), PublicKey: base64.RawURLEncoding.EncodeToString(k.public)}
}

// Sign signs a cert payload and returns the cert as raw JSON text.
func (k CertKey) Sign(payload map[string]any) string { return licensestub.SignCert(k.private, payload) }

// Trusted is the entry for the signing key of the stub.
func (l *LicenseStub) Trusted() TrustedKey {
	return TrustedKey{Alg: "Ed25519", Kid: l.Kid, PublicKey: l.PublicKey}
}

// WithTrustedKeys makes the test build accept the license certs signed by keys (CTXFLOW_TEST_PUBLIC_KEYS).
func WithTrustedKeys(keys ...TrustedKey) ServerOption {
	data, err := json.Marshal(keys)
	if err != nil {
		panic("integration: " + err.Error())
	}
	return WithEnv("CTXFLOW_TEST_PUBLIC_KEYS", string(data))
}
