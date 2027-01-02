package demoagent

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/credentials"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/demosample"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/envkeys"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projects"
)

const (
	// projectName is the name of the demo project (its slug follows), and the name of its ingest key.
	projectName = "demo-agent"
	// environmentSlug is the environment of the demo project that receives the traces.
	environmentSlug = "dev"
	// readKeyName is the name of the read keys the core mints for the service, to find the previous one and revoke it.
	readKeyName = "demo-agent-read"
	// nameTries is how many names (`demo-agent`, `demo-agent-2`, ...) are tried before giving up.
	nameTries = 20
)

// Ingester appends a decoded OTLP request to the chain; the ingest module implements it.
type Ingester = demosample.Ingester

// HardCaps says the monthly span hard cap of an organization.
type HardCaps = demosample.HardCaps

// Projects creates projects; the projects module implements it.
type Projects interface {
	Create(ctx context.Context, c tenant.Context, name, kind string) (projects.Project, error)
}

// IngestKeys creates and deletes the ingest keys of an environment; the envkeys module implements it.
type IngestKeys interface {
	Create(ctx context.Context, c tenant.Context, projectID, environmentID, name string) (envkeys.Created, error)
	Delete(ctx context.Context, c tenant.Context, projectID, environmentID, keyID string) error
}

// ServiceKeys manages the service keys of an organization; the credentials module implements it.
type ServiceKeys interface {
	ListServiceKeys(ctx context.Context, tenantID string) ([]credentials.Credential, error)
	CreateServiceKey(ctx context.Context, c credentials.Creator, in credentials.NewServiceKey) (credentials.Created, error)
	RevokeServiceKey(ctx context.Context, c tenant.Context, keyID string) (credentials.Credential, error)
	DeleteServiceKey(ctx context.Context, tenantID, keyID string) error
}

// Service holds the use cases of the demo agent.
type Service struct {
	pool    *db.Pool
	cfg     *Config
	client  *Client
	log     *slog.Logger
	now     func() time.Time
	project Projects
	ingKeys IngestKeys
	svcKeys ServiceKeys
	ingest  Ingester
	caps    HardCaps
}

// Deps are what the service uses of the other modules.
type Deps struct {
	Projects    Projects
	IngestKeys  IngestKeys
	ServiceKeys ServiceKeys
	Ingester    Ingester
	HardCaps    HardCaps
}

// NewService returns a Service of the demo agent that client calls (nil: the demo is off).
func NewService(pool *db.Pool, client *Client, d Deps, log *slog.Logger) *Service {
	s := &Service{
		pool: pool, client: client, log: log, now: time.Now,
		project: d.Projects, ingKeys: d.IngestKeys, svcKeys: d.ServiceKeys, ingest: d.Ingester, caps: d.HardCaps,
	}
	if client != nil {
		s.cfg = &client.cfg
	}
	return s
}

func notOn() error { return apierr.NewNotFound("The demo agent is not on") }

// Created is the demo project and where its sample data went.
type Created struct {
	Project       projects.Project
	EnvironmentID string
	SampleSpans   int
}

// isNameTaken reports whether err is the conflict of a project name that is in use.
func isNameTaken(err error) bool {
	var de *apierr.Error
	return errors.As(err, &de) && de.Code == apierr.Conflict && de.Message == projects.NameTakenMessage
}

// createProject inserts the demo project under the first free name: the demo is found by its kind, so the name is free.
func (s *Service) createProject(ctx context.Context, c tenant.Context) (projects.Project, error) {
	for attempt := 1; attempt < nameTries; attempt++ {
		name := projectName
		if attempt > 1 {
			name = projectName + "-" + strconv.Itoa(attempt)
		}
		p, err := s.project.Create(ctx, c, name, projects.KindDemo)
		if err == nil || !isNameTaken(err) {
			return p, err
		}
	}
	return s.project.Create(ctx, c, projectName+"-"+strconv.Itoa(nameTries), projects.KindDemo)
}

// Create makes the demo project (kind demo; CONFLICT when it exists) and loads its sample data into Development.
func (s *Service) Create(ctx context.Context, c tenant.Context) (Created, error) {
	if s.cfg == nil {
		return Created{}, notOn()
	}
	project, err := s.createProject(ctx, c)
	if err != nil {
		return Created{}, err
	}
	var environmentID string
	err = db.WithTenant(ctx, s.pool, c.TenantID, db.Options{ProjectID: project.ID, Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		id, found, err := findEnvironment(ctx, tx, c.TenantID, project.ID, environmentSlug)
		if err == nil && !found {
			err = apierr.NewNotFound("Environment not found")
		}
		environmentID = id
		return err
	})
	if err != nil {
		return Created{}, err
	}
	spans, err := demosample.Load(ctx, s.ingest, s.caps, ledger.Context{TenantID: c.TenantID, ProjectID: project.ID, EnvironmentID: environmentID}, s.now())
	if err != nil {
		return Created{}, err
	}
	return Created{Project: project, EnvironmentID: environmentID, SampleSpans: spans}, nil
}

// Session is an embed session of the demo project.
type Session struct {
	ProjectID     string
	EnvironmentID string
	EmbedURL      string
	Token         string
	Origin        string
	ExpiresAt     time.Time
}

// OpenSession opens an embed session of the demo project for the caller: it makes sure the service holds an ingest key
// of the Development environment and a read key of the project (the MCP server of this core, role viewer, limited to
// the project, with the policy expiry), then signs a short token for the iframe. The core issues only what the service
// says it lacks, because it cannot read a key again; a new read key revokes the previous one.
func (s *Service) OpenSession(ctx context.Context, c tenant.Context) (Session, error) {
	if s.cfg == nil {
		return Session{}, notOn()
	}
	if !s.client.Chat(ctx) {
		return Session{}, apierr.NewNotFound("The demo agent cannot chat")
	}
	projectID, environmentID, err := s.findDemo(ctx, c.TenantID)
	if err != nil {
		return Session{}, err
	}
	state, err := s.client.ProjectState(ctx, projectID)
	if err != nil {
		return Session{}, err
	}
	if state.NeedsKey || state.NeedsReadKey {
		if err := s.provisionKeys(ctx, c, projectID, environmentID, state); err != nil {
			return Session{}, err
		}
	}
	now := s.now()
	iat := now.Unix()
	exp := iat + embedTokenMaxSeconds
	token, err := SignEmbedToken(EmbedClaims{
		V: 1, Iss: "ctxflow-core", Aud: s.cfg.Origin, Sub: c.UserID, Tid: c.TenantID, Pid: projectID, Eid: environmentID,
		Iat: iat, Exp: exp, Jti: uuid.NewString(),
	}, s.cfg.Secret)
	if err != nil {
		return Session{}, err
	}
	return Session{
		ProjectID: projectID, EnvironmentID: environmentID, Token: token, Origin: s.cfg.Origin, ExpiresAt: time.Unix(exp, 0),
		EmbedURL: s.cfg.URL + "/embed?t=" + url.QueryEscape(token),
	}, nil
}

// findDemo is the live demo project of the tenant and its Development environment; NOT_FOUND when there is none.
func (s *Service) findDemo(ctx context.Context, tenantID string) (projectID, environmentID string, err error) {
	err = db.WithTenant(ctx, s.pool, tenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		id, found, err := loadDemo(ctx, tx, tenantID)
		if err != nil || !found {
			return notFoundDemo(err)
		}
		env, found, err := findEnvironment(ctx, tx, tenantID, id, environmentSlug)
		if err != nil || !found {
			return notFoundDemo(err)
		}
		projectID, environmentID = id, env
		return nil
	})
	return projectID, environmentID, err
}

// notFoundDemo is err, or the NOT_FOUND of a missing demo project when err is nil.
func notFoundDemo(err error) error {
	if err != nil {
		return err
	}
	return apierr.NewNotFound("Demo project not found")
}

// provisionKeys issues what the service lacks and registers it. The keys of this call were never handed out if the
// registration fails: they are deleted (each on its own) and the error is returned; the previous keys stay. A new read
// key revokes the previous one once the registration succeeded.
func (s *Service) provisionKeys(ctx context.Context, c tenant.Context, projectID, environmentID string, state ProjectState) error {
	reg := Registration{TenantID: c.TenantID, EnvironmentID: environmentID, OTLPEndpoint: s.cfg.OTLPEndpoint}
	var ingestID string
	if state.NeedsKey {
		created, err := s.ingKeys.Create(ctx, c, projectID, environmentID, projectName)
		if err != nil {
			return err
		}
		ingestID, reg.IngestKey = created.Key.ID, created.Secret
	}
	var read *credentials.Created
	err := func() error {
		if state.NeedsReadKey {
			created, err := s.svcKeys.CreateServiceKey(ctx, creatorOf(c), credentials.NewServiceKey{Name: readKeyName, Role: "viewer", ProjectID: projectID})
			if err != nil {
				return err
			}
			read = &created
			if created.Credential.ExpiresAt == nil {
				return apierr.New(apierr.Unavailable, "The read key has no expiry")
			}
			reg.ReadAccess = &ReadAccess{Key: created.Secret, ExpiresAt: wire.ISO(*created.Credential.ExpiresAt)}
		}
		_, err := s.client.Register(ctx, projectID, reg)
		return err
	}()
	if err != nil {
		s.discard(ctx, c, projectID, environmentID, ingestID, read)
		return err
	}
	if read != nil {
		s.revokeOldReadKeys(ctx, c, projectID, read.Credential.CreatedAt)
	}
	return nil
}

func creatorOf(c tenant.Context) credentials.Creator {
	return credentials.Creator{TenantID: c.TenantID, UserID: c.UserID, Role: c.Role}
}

// discard deletes the keys minted by a session whose registration failed; a failed delete is logged and never stops the
// rest.
func (s *Service) discard(ctx context.Context, c tenant.Context, projectID, environmentID, ingestID string, read *credentials.Created) {
	ctx = context.WithoutCancel(ctx)
	if ingestID != "" {
		if err := s.ingKeys.Delete(ctx, c, projectID, environmentID, ingestID); err != nil {
			s.log.Error("demo-agent.discard_key_failed", "projectId", projectID, "keyId", ingestID, "kind", "ingest", "error", err.Error())
		}
	}
	if read != nil {
		if err := s.svcKeys.DeleteServiceKey(ctx, c.TenantID, read.Credential.ID); err != nil {
			s.log.Error("demo-agent.discard_key_failed", "projectId", projectID, "keyId", read.Credential.ID, "kind", "read", "error", err.Error())
		}
	}
}

// revokeOldReadKeys revokes the read keys of the demo agent of projectID created before `before`. The service key list
// is the record: keys are told apart by name and by the project of their metadata, so a key a person made by hand with
// the name `demo-agent-read` in the demo project is revoked too (accepted). A key with unreadable metadata is skipped,
// and a failed revoke is logged (the name only) and never fails the session: the registration already succeeded.
func (s *Service) revokeOldReadKeys(ctx context.Context, c tenant.Context, projectID string, before time.Time) {
	rows, err := s.svcKeys.ListServiceKeys(ctx, c.TenantID)
	if err != nil {
		s.log.Warn("demo-agent.revoke_old_read_key_failed", "name", readKeyName)
		return
	}
	for _, row := range rows {
		if row.Name == nil || *row.Name != readKeyName || !row.CreatedAt.Before(before) {
			continue
		}
		meta, err := credentials.ParseServiceMetadata(row.Metadata)
		if err != nil || meta.ProjectID != projectID || !row.Enabled {
			continue
		}
		if _, err := s.svcKeys.RevokeServiceKey(ctx, c, row.ID); err != nil {
			s.log.Warn("demo-agent.revoke_old_read_key_failed", "name", readKeyName)
		}
	}
}
