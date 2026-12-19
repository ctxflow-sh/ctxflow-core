// Package licensestub is a stand-in for the license server, for tests: `POST /v1/activate`, `POST /v1/renew` and
// `GET /v1/org-cert` as the core calls them, signed with an Ed25519 key made at start (or given), and a control API
// (`/control/...`) on a second port that stays up when the license endpoints are stopped. The Go tests use it in
// process; the e2e start it as a process (cmd/licensestub). It never ships in the image.
package licensestub

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	day = int64(86_400)
	// signingPrefix is the prefix of the signed bytes: signingPrefix || JCS(payload) (RFC 8785).
	signingPrefix = "ctxflow-license-v1\n"
)

// Request is one call the stub received: its path, the names of the body fields, and the renewal token or key if any.
type Request struct {
	Path   string   `json:"path"`
	Fields []string `json:"fields"`
	Token  string   `json:"token,omitempty"`
	// Key is the license key of an activation by key.
	Key string `json:"key,omitempty"`
}

// license is a license of the stub.
type license struct {
	id           string
	plan         string
	features     []string
	maxInstances int
	subEnd       int64
	cancelled    bool
	// instances are the bound instances; the value is the index of the newest renewal token issued to the instance.
	instances map[string]int
}

// orgLicense is the license of one organization (org-scoped certificate): its cert is signed on each request, exp is
// the end of the paid period.
type orgLicense struct {
	id         string
	instanceID string
	plan       string
	features   []string
	limits     map[string]*int64
	periodEnd  int64
	// certOrgID is written into the cert when it is not the org asked for (tests a core that must refuse it).
	certOrgID string
}

// Stub is a running license-server stub.
type Stub struct {
	key       ed25519.PrivateKey
	rawPublic ed25519.PublicKey
	secret    []byte

	mu               sync.Mutex
	licenses         map[string]*license
	orgLicenses      map[string]*orgLicense
	activationTokens map[string]string
	requests         []Request
	clockOffset      int64
	dropNext         bool

	port       int
	license    *http.Server
	control    *http.Server
	controlURL string
}

// New starts the stub on the given ports (0 picks free ones) with a fresh signing key, or with key (an Ed25519
// private key) when it is not nil.
func New(port, controlPort int, key ed25519.PrivateKey) (*Stub, error) {
	if key == nil {
		var err error
		if _, key, err = ed25519.GenerateKey(rand.Reader); err != nil {
			return nil, err
		}
	}
	s := &Stub{
		key: key, secret: randomBytes(32), licenses: map[string]*license{}, orgLicenses: map[string]*orgLicense{},
		activationTokens: map[string]string{},
	}
	pub, ok := key.Public().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("not an Ed25519 key")
	}
	s.rawPublic = pub
	if err := s.listenLicense(port); err != nil {
		return nil, err
	}
	l, err := listen(controlPort)
	if err != nil {
		return nil, err
	}
	s.control = &http.Server{Handler: http.HandlerFunc(s.handleControl), ReadHeaderTimeout: 10 * time.Second}
	s.controlURL = "http://" + l.Addr().String()
	go func() { _ = s.control.Serve(l) }()
	return s, nil
}

// BaseURL is the base URL of /v1/activate and /v1/renew.
func (s *Stub) BaseURL() string { return "http://127.0.0.1:" + strconv.Itoa(s.port) }

// ControlURL is the base URL of the control API.
func (s *Stub) ControlURL() string { return s.controlURL }

// Port is the listening port of the license endpoints.
func (s *Stub) Port() int { return s.port }

// ControlPort is the listening port of the control API.
func (s *Stub) ControlPort() int {
	_, p, _ := net.SplitHostPort(s.controlURL[len("http://"):])
	n, _ := strconv.Atoi(p)
	return n
}

// KeyID is the id of the signing key: the first 16 hex characters of sha256 of the raw public key.
func (s *Stub) KeyID() string {
	sum := sha256.Sum256(s.rawPublic)
	return hex.EncodeToString(sum[:])[:16]
}

// PublicKey is the raw public key, base64url without padding.
func (s *Stub) PublicKey() string { return base64.RawURLEncoding.EncodeToString(s.rawPublic) }

// Close stops both servers.
func (s *Stub) Close() {
	s.mu.Lock()
	lic := s.license
	s.mu.Unlock()
	if lic != nil {
		_ = lic.Close()
	}
	_ = s.control.Close()
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("licensestub: " + err.Error())
	}
	return b
}

func listen(port int) (net.Listener, error) {
	return (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:"+strconv.Itoa(port))
}

// listenLicense starts the license endpoints on port (0: free); a restart reuses the port of the first start.
func (s *Stub) listenLicense(port int) error {
	l, err := listen(port)
	if err != nil {
		return err
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		return errors.New("listener without a TCP address")
	}
	srv := &http.Server{Handler: http.HandlerFunc(s.handleLicense), ReadHeaderTimeout: 10 * time.Second}
	s.mu.Lock()
	s.port, s.license = addr.Port, srv
	s.mu.Unlock()
	go func() { _ = srv.Serve(l) }()
	return nil
}

func (s *Stub) now() int64 { return time.Now().Unix() + s.clockOffset }

// tokenFor is renewal token n of an instance: HMAC(license, instance, counter). The stub keeps no plain text.
func (s *Stub) tokenFor(l *license, instanceID string, counter int) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = fmt.Fprintf(mac, "%s|%s|%d", l.id, instanceID, counter)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// jcs encodes v as canonical JSON (RFC 8785 for the values of the certs: sorted keys, integers, no HTML escaping).
func jcs(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic("licensestub: " + err.Error())
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// signed signs a payload as the cert envelope (raw JSON text).
func (s *Stub) signed(payload map[string]any) string {
	sig := ed25519.Sign(s.key, append([]byte(signingPrefix), jcs(payload)...))
	return string(jcs(map[string]any{
		"payload": payload,
		"signatures": []any{map[string]any{
			"alg": "Ed25519", "kid": s.KeyID(), "sig": base64.RawURLEncoding.EncodeToString(sig),
		}},
	}))
}

func notNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// certFor signs a cert for an instance: exp = min(now + 30 d, sub_end).
func (s *Stub) certFor(l *license, instanceID string) string {
	now := s.now()
	exp := min(now+30*day, l.subEnd)
	return s.signed(map[string]any{
		"v": 1, "license_id": l.id, "scope": "instance", "instance_id": instanceID, "plan": l.plan,
		"features": notNil(l.features), "limits": map[string]any{}, "iat": min(now, exp), "exp": exp, "sub_end": l.subEnd,
	})
}

// orgCertFor signs the current cert of an org license (iat is now, so a later one is newer).
func (s *Stub) orgCertFor(orgID string, l *orgLicense) string {
	now := s.now()
	if l.certOrgID != "" {
		orgID = l.certOrgID
	}
	limits := map[string]any{}
	for k, v := range l.limits {
		if v == nil {
			limits[k] = nil
		} else {
			limits[k] = *v
		}
	}
	return s.signed(map[string]any{
		"v": 1, "license_id": l.id, "scope": "org", "instance_id": l.instanceID, "org_id": orgID, "plan": l.plan,
		"features": notNil(l.features), "limits": limits, "iat": min(now, l.periodEnd), "exp": l.periodEnd, "sub_end": l.periodEnd,
	})
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// readObject reads a JSON body; an empty body is an empty object.
func readObject(r *http.Request) (map[string]any, error) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return map[string]any{}, nil
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	obj, isObj := v.(map[string]any)
	if !isObj {
		obj = map[string]any{}
	}
	return obj, nil
}

// text is the string value of key, "" when it is absent or not a string.
func text(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// field is String(value) of the key in the body, "" when it has none (as the log of the TypeScript stub did).
func field(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok {
		return ""
	}
	return fmt.Sprint(v)
}

// requiredString reads a field that must be present and a string (it may be empty), as z.string() does.
func requiredString(b map[string]any, key string) (string, bool) {
	v, isStr := b[key].(string)
	return v, isStr
}

// optionalString reads an optional field that, when present, must be a non-empty string (z.string().min(1).optional()).
func optionalString(b map[string]any, key string) (v string, valid bool) {
	raw, present := b[key]
	if !present {
		return "", true
	}
	v, isStr := raw.(string)
	return v, isStr && v != ""
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Stub) handleLicense(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.RequestURI(), "/v1/org-cert?") {
		s.orgCert(w, r)
		return
	}
	if r.Method != http.MethodPost {
		reply(w, http.StatusMethodNotAllowed, map[string]any{})
		return
	}
	body, err := readObject(r)
	if err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": "bad_request"})
		return
	}
	path := r.URL.RequestURI()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, Request{Path: path, Fields: keys(body), Token: field(body, "renewal_token"), Key: field(body, "key")})
	switch path {
	case "/v1/activate":
		s.activate(w, body)
	case "/v1/renew":
		s.renew(w, body)
	default:
		reply(w, http.StatusNotFound, map[string]any{})
	}
}

// instanceCall reports whether the body has the fields the instance sends on every call.
func instanceCall(b map[string]any) bool {
	return text(b, "instance_id") != "" && text(b, "domain") != "" && text(b, "version") != ""
}

// grant sends the grant, or (after drop-next) closes the connection once the request was processed.
func (s *Stub) grant(w http.ResponseWriter, l *license, instanceID string, counter int) {
	if s.dropNext {
		s.dropNext = false
		if h, isHijacker := w.(http.Hijacker); isHijacker {
			if conn, _, err := h.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
		return
	}
	reply(w, http.StatusOK, map[string]any{
		"cert": s.certFor(l, instanceID), "renewal_token": s.tokenFor(l, instanceID, counter), "server_time": s.now(),
	})
}

func (s *Stub) activate(w http.ResponseWriter, b map[string]any) {
	key, token := text(b, "key"), text(b, "activation_token")
	if (key == "" && token == "") || !instanceCall(b) {
		reply(w, http.StatusBadRequest, map[string]any{"error": "bad_request"})
		return
	}
	if key == "" {
		key = s.activationTokens[token]
	}
	l := s.licenses[key]
	switch {
	case l == nil:
		reply(w, http.StatusUnauthorized, map[string]any{"error": "invalid"})
		return
	case l.cancelled:
		reply(w, http.StatusGone, map[string]any{"error": "cancelled"})
		return
	}
	id := text(b, "instance_id")
	counter, bound := l.instances[id]
	if !bound {
		if len(l.instances) >= l.maxInstances {
			reply(w, http.StatusConflict, map[string]any{"error": "max_instances"})
			return
		}
		l.instances[id] = 0
	}
	s.grant(w, l, id, counter)
}

// renew is the renewal with acknowledge-by-use rotation: the tokens of counter n (newest) and n-1 are valid.
// Presenting n acknowledges it and issues n+1; presenting n-1 (the answer was lost) gets n again.
func (s *Stub) renew(w http.ResponseWriter, b map[string]any) {
	token, id := text(b, "renewal_token"), text(b, "instance_id")
	if token == "" || !instanceCall(b) {
		reply(w, http.StatusBadRequest, map[string]any{"error": "bad_request"})
		return
	}
	for _, l := range s.licenses {
		counter, bound := l.instances[id]
		if !bound {
			continue
		}
		current := token == s.tokenFor(l, id, counter)
		lost := counter > 0 && token == s.tokenFor(l, id, counter-1)
		if !current && !lost {
			continue
		}
		if l.cancelled {
			reply(w, http.StatusGone, map[string]any{"error": "cancelled"})
			return
		}
		if current {
			counter++
			l.instances[id] = counter
		}
		s.grant(w, l, id, counter)
		return
	}
	reply(w, http.StatusUnauthorized, map[string]any{"error": "invalid"})
}

// orgCert answers GET /v1/org-cert: the cert of an org, when the asking instance is the one it was set up for.
func (s *Stub) orgCert(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	names := make([]string, 0, len(q))
	for k := range q {
		names = append(names, k)
	}
	sort.Strings(names)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, Request{Path: "/v1/org-cert", Fields: names})
	l := s.orgLicenses[q.Get("org_id")]
	if l == nil || l.instanceID != q.Get("instance_id") {
		reply(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	reply(w, http.StatusOK, map[string]any{"cert": s.orgCertFor(q.Get("org_id"), l)})
}

// answer is the status and JSON body of a control endpoint.
type answer struct {
	status int
	body   any
}

func ok(body any) answer {
	if body == nil {
		body = map[string]any{}
	}
	return answer{http.StatusOK, body}
}

var (
	notFound   = answer{http.StatusNotFound, map[string]any{}}
	badRequest = answer{http.StatusBadRequest, map[string]any{"error": "bad_request"}}
)

func (s *Stub) handleControl(w http.ResponseWriter, r *http.Request) {
	path := r.URL.RequestURI()
	if r.Method == http.MethodGet && path == "/control/requests" {
		s.mu.Lock()
		out := append([]Request{}, s.requests...)
		s.mu.Unlock()
		reply(w, http.StatusOK, out)
		return
	}
	body, err := readObject(r)
	if err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": "bad_request"})
		return
	}
	a := s.route(path, body)
	reply(w, a.status, a.body)
}

// positiveInt reads an optional positive integer field: ok is false when it is present but not one.
func positiveInt(b map[string]any, key string) (n int64, present, valid bool) {
	v, has := b[key]
	if !has {
		return 0, false, true
	}
	f, isNum := v.(float64)
	if !isNum || f != float64(int64(f)) || f <= 0 {
		return 0, true, false
	}
	return int64(f), true, true
}

// stringList reads an optional list of strings: ok is false when it is present but not one.
func stringList(b map[string]any, key string) (list []string, present, valid bool) {
	v, has := b[key]
	if !has {
		return nil, false, true
	}
	items, isList := v.([]any)
	if !isList {
		return nil, true, false
	}
	list = []string{}
	for _, it := range items {
		str, isStr := it.(string)
		if !isStr {
			return nil, true, false
		}
		list = append(list, str)
	}
	return list, true, true
}

func (s *Stub) route(path string, b map[string]any) answer {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch path {
	case "/control/license":
		return s.setLicense(b)
	case "/control/org-license":
		return s.setOrgLicense(b)
	case "/control/push-org-cert":
		return s.pushOrgCert(b)
	case "/control/cancel":
		return s.cancel(b)
	case "/control/bind":
		return s.bind(b)
	case "/control/activation-token":
		return s.activationToken(b)
	case "/control/clock":
		f, isNum := b["offset_seconds"].(float64)
		if !isNum || f != float64(int64(f)) {
			return badRequest
		}
		s.clockOffset = int64(f)
		return ok(nil)
	case "/control/clear-requests":
		s.requests = nil
		return ok(nil)
	case "/control/drop-next":
		s.dropNext = true
		return ok(nil)
	case "/control/stop":
		_ = s.license.Close()
		return ok(nil)
	case "/control/start":
		s.mu.Unlock()
		err := s.listenLicense(s.port)
		s.mu.Lock()
		if err != nil {
			return answer{http.StatusInternalServerError, map[string]any{"error": err.Error()}}
		}
		return ok(nil)
	}
	return notFound
}

func (s *Stub) cancel(b map[string]any) answer {
	key, valid := requiredString(b, "key")
	if !valid {
		return badRequest
	}
	l := s.licenses[key]
	if l == nil {
		return notFound
	}
	l.cancelled = true
	return ok(nil)
}

func (s *Stub) bind(b map[string]any) answer {
	key, validKey := requiredString(b, "key")
	instance, validInstance := requiredString(b, "instance_id")
	if !validKey || !validInstance {
		return badRequest
	}
	if l := s.licenses[key]; l != nil {
		l.instances[instance] = 0
	}
	return ok(nil)
}

func (s *Stub) activationToken(b map[string]any) answer {
	key, valid := requiredString(b, "key")
	if !valid {
		return badRequest
	}
	token := base64.RawURLEncoding.EncodeToString(randomBytes(24))
	s.activationTokens[token] = key
	return ok(map[string]any{"activation_token": token})
}

func newLicenseID() string { return "lic_" + hex.EncodeToString(randomBytes(6)) }

func (s *Stub) setLicense(b map[string]any) answer {
	key := text(b, "key")
	if key == "" {
		return badRequest
	}
	known := s.licenses[key]
	l := &license{id: newLicenseID(), plan: "plan_a", maxInstances: 3, subEnd: s.now() + 365*day, instances: map[string]int{}}
	if known != nil {
		*l = *known
	}
	plan, validPlan := optionalString(b, "plan")
	if !validPlan {
		return badRequest
	}
	if plan != "" {
		l.plan = plan
	}
	features, hasFeatures, valid := stringList(b, "features")
	maxInstances, hasMax, validMax := positiveInt(b, "max_instances")
	subEnd, hasEnd, validEnd := positiveInt(b, "sub_end")
	if !valid || !validMax || !validEnd {
		return badRequest
	}
	if hasFeatures {
		l.features = features
	}
	if hasMax {
		l.maxInstances = int(maxInstances)
	}
	if hasEnd {
		l.subEnd = subEnd
	}
	s.licenses[key] = l
	return ok(nil)
}

// limitValues reads the limits of an org license: positive integers or null.
func limitValues(b map[string]any) (map[string]*int64, bool) {
	raw, has := b["limits"]
	if !has {
		return nil, true
	}
	obj, isObj := raw.(map[string]any)
	if !isObj {
		return nil, false
	}
	out := map[string]*int64{}
	for k, v := range obj {
		if v == nil {
			out[k] = nil
			continue
		}
		f, isNum := v.(float64)
		if !isNum || f != float64(int64(f)) || f <= 0 {
			return nil, false
		}
		n := int64(f)
		out[k] = &n
	}
	return out, true
}

func (s *Stub) setOrgLicense(b map[string]any) answer {
	orgID, instanceID := text(b, "org_id"), text(b, "instance_id")
	features, _, validFeatures := stringList(b, "features")
	limits, validLimits := limitValues(b)
	periodEnd, hasEnd, validEnd := positiveInt(b, "period_end")
	plan, validPlan := optionalString(b, "plan")
	certOrgID, validCert := optionalString(b, "cert_org_id")
	if orgID == "" || instanceID == "" || !validFeatures || !validLimits || !validEnd || !validPlan || !validCert {
		return badRequest
	}
	l := &orgLicense{id: newLicenseID(), instanceID: instanceID, plan: "plan_a", features: features, limits: limits, certOrgID: certOrgID}
	if known := s.orgLicenses[orgID]; known != nil {
		l.id = known.id
	}
	if plan != "" {
		l.plan = plan
	}
	if l.limits == nil {
		l.limits = map[string]*int64{}
	}
	l.periodEnd = s.now() + 30*day
	if hasEnd {
		l.periodEnd = periodEnd
	}
	s.orgLicenses[orgID] = l
	return ok(nil)
}

// pushOrgCert pushes the cert of an org to a core (POST <core_url>/api/license/org-cert) and returns its status.
func (s *Stub) pushOrgCert(b map[string]any) answer {
	orgID, validOrg := requiredString(b, "org_id")
	coreURL, validURL := requiredString(b, "core_url")
	if !validOrg || !validURL {
		return badRequest
	}
	l := s.orgLicenses[orgID]
	if l == nil {
		return notFound
	}
	target, err := url.JoinPath(coreURL, "/api/license/org-cert")
	if err != nil {
		return badRequest
	}
	body, _ := json.Marshal(map[string]any{"cert": s.orgCertFor(orgID, l)})
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return badRequest
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 30 * time.Second}
	// Do not hold the lock while the core answers: it may call this stub back.
	s.mu.Unlock()
	resp, err := client.Do(req)
	s.mu.Lock()
	if err != nil {
		return badRequest // the stub answers a failed push as a bad request, as its first version did
	}
	_ = resp.Body.Close()
	return ok(map[string]any{"status": resp.StatusCode})
}
