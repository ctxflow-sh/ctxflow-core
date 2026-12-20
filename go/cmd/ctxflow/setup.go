package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/credentials"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/demosample"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/environments"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/envkeys"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/organizations"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/config"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	platformmail "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projection"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projects"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// The defaults of `ctxflow setup` when a flag is not given.
const (
	defaultSetupEmail   = "admin@ctxflow.local"
	defaultSetupName    = "Admin"
	defaultSetupOrg     = "Default"
	defaultSetupProject = "My project"
	// setupIngestKeyName and setupServiceKeyName are the names of the two keys that setup creates.
	setupIngestKeyName  = "setup-ingest"
	setupServiceKeyName = "setup-mcp"
	// setupEnvironment is the environment that gets the ingest key and the sample data.
	setupEnvironment = "dev"
	// generatedPasswordBytes is the random bytes of a generated password (hex: twice as many characters).
	generatedPasswordBytes = 12
)

const setupUsage = `usage: ctxflow setup [options]

  Sets up an empty instance without a browser: the first admin (password sign-in), an organization, a project with
  its dev, staging and prod environments, an ingest key for dev and a viewer service key for the MCP server. It works
  against the database (CTXFLOW_DATABASE_URL, the ctxflow_app role; the schema must be migrated) and needs
  CTXFLOW_BASE_URL. It refuses, and changes nothing, when the instance already has a user.

  --email <email>     admin email (default ` + defaultSetupEmail + `)
  --name <name>       admin name (default ` + defaultSetupName + `)
  --password <pw>     admin password, 12 to 128 characters (default: a random one, printed once)
  --org <name>        organization name (default "` + defaultSetupOrg + `")
  --project <name>    project name (default "` + defaultSetupProject + `")
  --sample            load the sample data (a week of traces) into the dev environment
  --json              print one JSON object on stdout instead of lines

  The secrets (password, keys) are shown once: they cannot be read again. The admin email must also be in
  CTXFLOW_INSTANCE_ADMINS of the server for the instance-admin routes.`

// setupArgs is the parsed command line of `ctxflow setup`.
type setupArgs struct {
	email, name, password, org, project string
	sample, json, help                  bool
}

func parseSetupArgs(args []string) (setupArgs, error) {
	var a setupArgs
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.email, "email", defaultSetupEmail, "")
	fs.StringVar(&a.name, "name", defaultSetupName, "")
	fs.StringVar(&a.password, "password", "", "")
	fs.StringVar(&a.org, "org", defaultSetupOrg, "")
	fs.StringVar(&a.project, "project", defaultSetupProject, "")
	fs.BoolVar(&a.sample, "sample", false, "")
	fs.BoolVar(&a.json, "json", false, "")
	fs.BoolVar(&a.help, "help", false, "")
	fs.BoolVar(&a.help, "h", false, "")
	if err := fs.Parse(args); err != nil {
		return a, err
	}
	if fs.NArg() > 0 {
		return a, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	a.email, a.name = strings.ToLower(strings.TrimSpace(a.email)), strings.TrimSpace(a.name)
	a.org, a.project = strings.TrimSpace(a.org), strings.TrimSpace(a.project)
	return a, nil
}

// setupProblem says what is wrong with the input of `setup`, if anything.
func setupProblem(a setupArgs, base string) string {
	if base == "" {
		return baseURLVar + " is not set (the public URL of the server)"
	}
	if !auth.ValidEmail(a.email) {
		return fmt.Sprintf("--email %q is not an email address", a.email)
	}
	if a.password != "" && (len(a.password) < auth.PasswordMinLength || len(a.password) > auth.PasswordMaxLength) {
		return fmt.Sprintf("--password must have %d to %d characters", auth.PasswordMinLength, auth.PasswordMaxLength)
	}
	if a.name == "" || a.org == "" || a.project == "" {
		return "--name, --org and --project cannot be empty"
	}
	return ""
}

// randomPassword is a random password of 2*generatedPasswordBytes hex characters.
func randomPassword() (string, error) {
	b := make([]byte, generatedPasswordBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random password: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// setupEnvironmentOut is an environment of the new project.
type setupEnvironmentOut struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// setupOutput is what `setup` created, with the secrets that cannot be read again. Fields stay empty until their step
// has run, so a failure prints what exists.
type setupOutput struct {
	BaseURL string `json:"baseUrl"`
	WebURL  string `json:"webUrl"`
	Admin   struct {
		ID       string `json:"id"`
		Email    string `json:"email"`
		Password string `json:"password"`
	} `json:"admin"`
	Organization struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Slug string `json:"slug"`
	} `json:"organization"`
	Project struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Slug string `json:"slug"`
	} `json:"project"`
	Environments []setupEnvironmentOut `json:"environments"`
	IngestKey    struct {
		Environment  string `json:"environment"`
		Secret       string `json:"secret"`
		OTLPEndpoint string `json:"otlpEndpoint"`
	} `json:"ingestKey"`
	ServiceKey struct {
		Role      string `json:"role"`
		Secret    string `json:"secret"`
		MCPURL    string `json:"mcpUrl"`
		ExpiresAt string `json:"expiresAt"`
	} `json:"serviceKey"`
	SampleSpans int    `json:"sampleSpans"`
	Hint        string `json:"hint"`
	Error       string `json:"error,omitempty"`
}

// setupDeps are the services that `setup` calls, built like the server builds them but with no route and no
// background job.
type setupDeps struct {
	accounts *auth.Accounts
	orgs     *organizations.Service
	projects *projects.Service
	envs     *environments.Service
	keys     *envkeys.Service
	creds    *credentials.Service
	ingest   *ingest.Service
	meter    *limits.Service
}

func newSetupDeps(pool *db.Pool, base, email string, getenv func(string) string, logger *slog.Logger) (*setupDeps, error) {
	licenseCfg, err := license.ConfigFromEnv(getenv)
	if err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}
	retention, err := config.LedgerRetentionFromEnv(getenv)
	if err != nil {
		return nil, err
	}
	maxDays, err := credentials.ParseServiceMaxDays(getenv("CTXFLOW_SERVICE_KEY_MAX_DAYS"))
	if err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}
	bg := &background.Group{}
	licenses := license.NewService(pool, licenseCfg, logger, bg)
	meter := limits.NewService(pool, licenses, logger)
	mailer, err := platformmail.New(platformmail.Config{}, logger)
	if err != nil {
		return nil, err
	}
	// The CLI runs with the database credentials, which is more than the operator list of the server: the given email
	// is the admin of this one call, and password sign-in is on. The HTTP setup route keeps its own rules.
	accounts := auth.NewAccounts(pool, auth.AccountsConfig{
		BaseURL: base, Methods: auth.Methods{auth.MethodPassword}, Admins: map[string]bool{email: true},
	}, mailer, nil, logger)
	projections := projection.NewService(pool, logger)
	return &setupDeps{
		accounts: accounts,
		orgs:     organizations.NewService(pool, licenses, mailer, base, logger),
		// Create never deletes, so these two need no purger.
		projects: projects.NewService(pool, licenses, nil, retention),
		envs:     environments.NewService(pool, licenses, nil, retention),
		keys:     envkeys.NewService(pool),
		creds:    credentials.NewService(pool, logger, maxDays),
		ingest:   ingest.NewService(pool, ledger.NewService(pool), spantext.NewService(pool), ingest.HardCapFunc(meter.HardCap), logger, bg, projections.Hook),
		meter:    meter,
	}, nil
}

// stepError is the step that failed and why.
type stepError struct {
	step string
	err  error
}

func (f *stepError) Error() string { return f.step + ": " + f.err.Error() }
func (f *stepError) Unwrap() error { return f.err }

func atStep(step string, err error) error {
	if err == nil {
		return nil
	}
	return &stepError{step: step, err: err}
}

// setupAdmin creates the first admin; the refusal of a used instance is its own message.
func (d *setupDeps) setupAdmin(ctx context.Context, a setupArgs, out *setupOutput) (auth.User, error) {
	session, err := d.accounts.SignUp(ctx, auth.NewAccountInput{Name: a.name, Email: a.email, Password: a.password, Entry: auth.EntrySetup})
	if err != nil {
		return auth.User{}, atStep("admin", err)
	}
	out.Admin.ID, out.Admin.Email, out.Admin.Password = session.User.ID, session.User.Email, a.password
	return session.User, nil
}

// setupTenant creates the organization and the project with its environments, and reads the environments back.
func (d *setupDeps) setupTenant(ctx context.Context, a setupArgs, user auth.User, out *setupOutput) (tenant.Context, error) {
	slug, err := names.Slug(a.org)
	if err != nil {
		return tenant.Context{}, atStep("organization", err)
	}
	created, err := d.orgs.Create(ctx, organizations.Caller{UserID: user.ID, Email: user.Email, EmailVerified: true},
		organizations.CreateOrganizationInput{Name: a.org, Slug: slug, KeepActive: true})
	if err != nil {
		return tenant.Context{}, atStep("organization", err)
	}
	out.Organization.ID, out.Organization.Name, out.Organization.Slug = created.Organization.ID, created.Organization.Name, created.Organization.Slug
	c := tenant.Context{TenantID: created.Organization.ID, UserID: user.ID, Role: created.Member.Role}
	project, err := d.projects.Create(ctx, c, a.project, projects.KindStandard)
	if err != nil {
		return c, atStep("project", err)
	}
	out.Project.ID, out.Project.Name, out.Project.Slug = project.ID, project.Name, project.Slug
	rows, err := d.envs.List(ctx, c, project.ID)
	if err != nil {
		return c, atStep("environments", err)
	}
	for _, r := range rows {
		out.Environments = append(out.Environments, setupEnvironmentOut{ID: r.ID, Name: r.Name, Slug: r.Slug})
	}
	return c, nil
}

// setupKeys creates the ingest key of the dev environment and the viewer service key of the project.
func (d *setupDeps) setupKeys(ctx context.Context, c tenant.Context, base string, out *setupOutput) error {
	env, ok := environmentBySlug(out.Environments, setupEnvironment)
	if !ok {
		return atStep("ingest key", errors.New("the project has no "+setupEnvironment+" environment"))
	}
	ingestKey, err := d.keys.Create(ctx, c, out.Project.ID, env.ID, setupIngestKeyName)
	if err != nil {
		return atStep("ingest key", err)
	}
	out.IngestKey.Environment, out.IngestKey.Secret, out.IngestKey.OTLPEndpoint = env.Slug, ingestKey.Secret, base+"/v1/traces"
	svc, err := d.creds.CreateServiceKey(ctx, credentials.Creator{TenantID: c.TenantID, UserID: c.UserID, Role: c.Role},
		credentials.NewServiceKey{Name: setupServiceKeyName, Role: "viewer", ProjectID: out.Project.ID})
	if err != nil {
		return atStep("service key", err)
	}
	out.ServiceKey.Role, out.ServiceKey.Secret, out.ServiceKey.MCPURL = "viewer", svc.Secret, base+"/api/v1/mcp"
	if svc.Credential.ExpiresAt != nil {
		out.ServiceKey.ExpiresAt = svc.Credential.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return nil
}

func environmentBySlug(envs []setupEnvironmentOut, slug string) (setupEnvironmentOut, bool) {
	for _, e := range envs {
		if e.Slug == slug {
			return e, true
		}
	}
	return setupEnvironmentOut{}, false
}

// setupSample loads the sample data into the dev environment.
func (d *setupDeps) setupSample(ctx context.Context, c tenant.Context, out *setupOutput) error {
	env, _ := environmentBySlug(out.Environments, setupEnvironment)
	spans, err := demosample.Load(ctx, d.ingest, d.meter, ledger.Context{TenantID: c.TenantID, ProjectID: out.Project.ID, EnvironmentID: env.ID}, time.Now())
	out.SampleSpans = spans
	return atStep("sample data", err)
}

// runSetup runs the steps in order; each is its own transaction, so out holds what exists when one fails.
func (d *setupDeps) runSetup(ctx context.Context, a setupArgs, base string, out *setupOutput) error {
	user, err := d.setupAdmin(ctx, a, out)
	if err != nil {
		return err
	}
	c, err := d.setupTenant(ctx, a, user, out)
	if err != nil {
		return err
	}
	if err := d.setupKeys(ctx, c, base, out); err != nil {
		return err
	}
	if a.sample {
		err = d.setupSample(ctx, c, out)
	}
	// The ingest service tallies in the background: write what is pending before the process ends.
	d.ingest.Flush(ctx)
	return err
}

// runSetupCommand is the `ctxflow setup` subcommand: it returns the exit code.
func runSetupCommand(ctx context.Context, args []string, getenv func(string) string, out, errOut io.Writer) int {
	a, err := parseSetupArgs(args)
	if err != nil {
		say(errOut, "setup: %s\n%s\n", errorLine(err), setupUsage)
		return exitFailed
	}
	if a.help {
		say(out, "%s\n", setupUsage)
		return exitOK
	}
	base := strings.TrimRight(strings.TrimSpace(getenv(baseURLVar)), "/")
	if p := setupProblem(a, base); p != "" {
		say(errOut, "setup: %s\n%s\n", p, setupUsage)
		return exitFailed
	}
	dbURL := strings.TrimSpace(getenv(databaseURLVar))
	if dbURL == "" {
		say(errOut, "setup: %s is not set (Postgres URL of the ctxflow_app role).\n", databaseURLVar)
		return exitFailed
	}
	redact := func(err error) string { return strings.ReplaceAll(errorLine(err), dbURL, "<url>") }
	pool, err := db.Open(ctx, db.Config{URL: dbURL})
	if err != nil {
		say(errOut, "setup: %s\n", redact(err))
		return exitFailed
	}
	defer pool.Close()
	if a.password == "" {
		if a.password, err = randomPassword(); err != nil {
			say(errOut, "setup: %s\n", redact(err))
			return exitFailed
		}
	}
	deps, err := newSetupDeps(pool, base, a.email, getenv, slog.New(slog.DiscardHandler))
	if err != nil {
		say(errOut, "setup: %s\n", redact(err))
		return exitFailed
	}
	result := &setupOutput{BaseURL: base, WebURL: base}
	result.Hint = "Add " + a.email + " to CTXFLOW_INSTANCE_ADMINS of the server to use the instance-admin routes. The secrets above are shown once."
	runErr := deps.runSetup(ctx, a, base, result)
	return reportSetup(a, result, runErr, redact, out, errOut)
}

// reportSetup prints the result and says how the run ended.
func reportSetup(a setupArgs, result *setupOutput, runErr error, redact func(error) string, out, errOut io.Writer) int {
	if runErr != nil {
		result.Error = setupErrorMessage(runErr, redact)
	}
	if result.Admin.ID == "" {
		// Nothing was created: there is nothing to print but the reason.
		say(errOut, "setup: %s\n", result.Error)
		return exitFailed
	}
	if a.json {
		printSetupJSON(result, out)
	} else {
		printSetupText(result, out)
	}
	if runErr != nil {
		say(errOut, "setup: %s\nThe steps before it were done and are listed above; they are not undone.\n", result.Error)
		return exitFailed
	}
	return exitOK
}

// setupErrorMessage is the line that says why setup stopped.
func setupErrorMessage(err error, redact func(error) string) string {
	var f *stepError
	if errors.As(err, &f) && f.step == "admin" && isAlreadySetUp(f.err) {
		return "the instance is already set up (it has a user). Nothing was changed."
	}
	return redact(err)
}

// isAlreadySetUp reports whether err is the refusal of a setup on an instance that has a user.
func isAlreadySetUp(err error) bool {
	var de *apierr.Error
	return errors.As(err, &de) && de.Code == apierr.AlreadySetUp
}

func printSetupJSON(result *setupOutput, out io.Writer) {
	b, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		say(out, "{\"error\":%q}\n", err.Error())
		return
	}
	say(out, "%s\n", b)
}

func printSetupText(r *setupOutput, out io.Writer) {
	say(out, "web url          %s\n", r.WebURL)
	say(out, "admin email      %s\n", r.Admin.Email)
	say(out, "admin password   %s\n", r.Admin.Password)
	say(out, "organization     %s (%s) %s\n", r.Organization.Name, r.Organization.Slug, r.Organization.ID)
	say(out, "project          %s (%s) %s\n", r.Project.Name, r.Project.Slug, r.Project.ID)
	for _, e := range r.Environments {
		say(out, "environment      %s %s\n", e.Slug, e.ID)
	}
	if r.IngestKey.Secret != "" {
		say(out, "ingest key       %s (%s)\n", r.IngestKey.Secret, r.IngestKey.Environment)
		say(out, "otlp endpoint    %s\n", r.IngestKey.OTLPEndpoint)
	}
	if r.ServiceKey.Secret != "" {
		say(out, "service key      %s (%s, expires %s)\n", r.ServiceKey.Secret, r.ServiceKey.Role, r.ServiceKey.ExpiresAt)
		say(out, "mcp url          %s\n", r.ServiceKey.MCPURL)
	}
	if r.SampleSpans > 0 {
		say(out, "sample spans     %d\n", r.SampleSpans)
	}
	say(out, "%s\n", r.Hint)
}
