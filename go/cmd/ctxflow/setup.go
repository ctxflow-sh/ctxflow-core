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
	"strconv"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/credentials"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/demosample"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/environments"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/envkeys"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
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
	// setupDrainTimeout is how long setup waits for the background work before it cancels it.
	setupDrainTimeout = 10 * time.Second
)

const setupUsage = `usage: ctxflow setup [options]

  Sets up an empty instance without a browser: the first admin (password sign-in), an organization, a project with
  its dev, staging and prod environments, an ingest key for dev and a viewer service key for the MCP server. It works
  against the database (CTXFLOW_DATABASE_URL, the ctxflow_app role; the schema must be migrated) and needs
  CTXFLOW_BASE_URL. It refuses, and changes nothing, when the instance already has a user.

  --email <email>     admin email (default: the first address of CTXFLOW_INSTANCE_ADMINS, else ` + defaultSetupEmail + `)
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

func parseSetupArgs(args []string, getenv func(string) string) (setupArgs, error) {
	var a setupArgs
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.email, "email", "", "")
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
	if a.email == "" {
		a.email = firstInstanceAdmin(getenv(instanceAdminsVar))
	}
	a.org, a.project = strings.TrimSpace(a.org), strings.TrimSpace(a.project)
	return a, nil
}

// instanceAdminsVar is the variable of the server with the emails of the instance administrators.
const instanceAdminsVar = "CTXFLOW_INSTANCE_ADMINS"

// firstInstanceAdmin is the first address of the instance admins list (as auth.InstanceAdmins reads it), or the
// default email when the list is empty.
func firstInstanceAdmin(raw string) string {
	for entry := range strings.SplitSeq(raw, ",") {
		if entry = strings.ToLower(strings.TrimSpace(entry)); entry != "" {
			return entry
		}
	}
	return defaultSetupEmail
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
	Hint        string `json:"hint,omitempty"`
	Error       string `json:"error,omitempty"`
	Code        string `json:"code,omitempty"`
	// Warnings are problems that did not stop the setup.
	Warnings []string `json:"warnings,omitempty"`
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
	// bg tracks the background work of the services (the first ignored-span tally, a license sync).
	bg *background.Group
	// admins are the instance admins of the environment setup runs in (CTXFLOW_INSTANCE_ADMINS).
	admins map[string]bool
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
	// is the admin of this one call (password sign-in was checked to be on). The HTTP setup route keeps its own rules.
	accounts := auth.NewAccounts(pool, auth.AccountsConfig{
		BaseURL: base, Methods: auth.Methods{auth.MethodPassword}, Admins: map[string]bool{email: true},
	}, mailer, nil, logger)
	projections := projection.NewService(pool, logger)
	return &setupDeps{
		accounts: accounts,
		orgs:     organizations.NewService(pool, licenses, mailer, base, logger),
		// Create never deletes, so these two need no purger.
		projects: projects.NewService(pool, licenses, nil, evals.NewService(pool, licenses), retention),
		envs:     environments.NewService(pool, licenses, nil, retention),
		keys:     envkeys.NewService(pool),
		creds:    credentials.NewService(pool, logger, maxDays),
		ingest:   ingest.NewService(pool, ledger.NewService(pool), spantext.NewService(pool), evals.NewService(pool, licenses), ingest.HardCapFunc(meter.HardCap), logger, bg, projections.Hook),
		meter:    meter,
		bg:       bg,
		admins:   auth.InstanceAdmins(getenv(instanceAdminsVar)),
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
	if !d.admins[a.email] {
		out.Hint = "Add " + a.email + " to CTXFLOW_INSTANCE_ADMINS in the environment of the server (setup's own environment does not list it) to use the instance-admin routes."
	}
	// The sign-up opened a session that nobody gets the token of: drop it, so no dead credential stays. It is only
	// clean-up: a failure is a warning, and the steps go on.
	if err := d.accounts.SignOut(ctx, session.Token); err != nil {
		out.Warnings = append(out.Warnings, "the session opened by the sign-up could not be deleted: "+errorLine(err))
	}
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

// finish waits for the background work of the services, up to setupDrainTimeout, and then writes the ignored tallies
// still pending, like `drain` of the server. It runs before the pool closes.
func (d *setupDeps) finish(ctx context.Context) {
	waitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), setupDrainTimeout)
	defer cancel()
	if err := d.bg.Wait(waitCtx); err != nil {
		d.bg.Cancel()
		settle, cancelSettle := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		_ = d.bg.Wait(settle) // the tasks end as their context does
		cancelSettle()
	}
	d.ingest.Flush(context.WithoutCancel(ctx))
}

// runSetup runs the steps in order; each is its own transaction, so out holds what exists when one fails.
func (d *setupDeps) runSetup(ctx context.Context, a setupArgs, base string, out *setupOutput) error {
	defer d.finish(ctx)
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
	return err
}

// The stable codes of a failed setup, in the "code" field of the JSON object.
const (
	codeInvalidInput     = "invalid_input"
	codeInvalidConfig    = "invalid_config"
	codeConnectionFailed = "connection_failed"
	codeAlreadySetUp     = "already_set_up"
	codePasswordDisabled = "password_disabled"
	codeStepFailed       = "step_failed"
)

// codedError is an error with the stable code of the failure.
type codedError struct {
	code string
	err  error
}

func (e *codedError) Error() string { return e.err.Error() }
func (e *codedError) Unwrap() error { return e.err }

func coded(code string, err error) error { return &codedError{code: code, err: err} }

// checkPasswordEnabled refuses when the server's sign-in methods (CTXFLOW_AUTH_METHODS, parsed like the server does)
// leave out the password: the admin password would not sign in.
func checkPasswordEnabled(getenv func(string) string) error {
	methods, err := auth.ParseMethods(getenv("CTXFLOW_AUTH_METHODS"), false)
	if err != nil {
		return coded(codeInvalidConfig, err)
	}
	if !methods.Has(auth.MethodPassword) {
		return coded(codePasswordDisabled, errors.New("CTXFLOW_AUTH_METHODS does not include password: the admin password could not sign in. Nothing was changed"))
	}
	return nil
}

// executeSetup checks the environment, opens the database and runs the steps. Its error is coded.
func executeSetup(ctx context.Context, a setupArgs, base string, getenv func(string) string, result *setupOutput) error {
	dbURL := strings.TrimSpace(getenv(databaseURLVar))
	if dbURL == "" {
		return coded(codeInvalidConfig, errors.New(databaseURLVar+" is not set (Postgres URL of the ctxflow_app role)"))
	}
	if err := checkPasswordEnabled(getenv); err != nil {
		return err
	}
	pool, err := db.Open(ctx, db.Config{URL: dbURL})
	if err != nil {
		return redactedError(coded(codeConnectionFailed, err), dbURL)
	}
	defer pool.Close()
	// The pool connects on first use: ping now, so a database that cannot be reached is a connection failure.
	if err := pool.Ping(ctx); err != nil {
		return redactedError(coded(codeConnectionFailed, err), dbURL)
	}
	if a.password == "" {
		if a.password, err = randomPassword(); err != nil {
			return coded(codeStepFailed, err)
		}
	}
	deps, err := newSetupDeps(pool, base, a.email, getenv, slog.New(slog.DiscardHandler))
	if err != nil {
		return coded(codeInvalidConfig, err)
	}
	err = deps.runSetup(ctx, a, base, result)
	if err != nil && !errors.As(err, new(*codedError)) {
		err = coded(setupCodeOf(err), err)
	}
	return redactedError(err, dbURL)
}

// redactedError is err with the database URL taken out of its message, and its code kept.
func redactedError(err error, dbURL string) error {
	if err == nil {
		return nil
	}
	code := codeStepFailed
	if ce, ok := errors.AsType[*codedError](err); ok {
		code = ce.code
	}
	return coded(code, errors.New(strings.ReplaceAll(errorLine(err), dbURL, "<url>")))
}

// setupCodeOf is the code of a failed step.
func setupCodeOf(err error) string {
	var f *stepError
	if errors.As(err, &f) && f.step == "admin" && isAlreadySetUp(f.err) {
		return codeAlreadySetUp
	}
	return codeStepFailed
}

// jsonRequested reports whether args ask for --json, also as --json=<bool>, when the flags could not be parsed.
func jsonRequested(args []string) bool {
	for _, arg := range args {
		name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		if name != "json" || !strings.HasPrefix(arg, "-") {
			continue
		}
		if on, err := strconv.ParseBool(value); !hasValue || (err == nil && on) {
			return true
		}
	}
	return false
}

// runSetupCommand is the `ctxflow setup` subcommand: it returns the exit code.
func runSetupCommand(ctx context.Context, args []string, getenv func(string) string, out, errOut io.Writer) int {
	a, err := parseSetupArgs(args, getenv)
	if err != nil {
		a.json = jsonRequested(args)
		return reportSetup(a, &setupOutput{}, coded(codeInvalidInput, err), out, errOut)
	}
	if a.help {
		say(out, "%s\n", setupUsage)
		return exitOK
	}
	base := strings.TrimRight(strings.TrimSpace(getenv(baseURLVar)), "/")
	if p := setupProblem(a, base); p != "" {
		return reportSetup(a, &setupOutput{}, coded(codeInvalidInput, errors.New(p)), out, errOut)
	}
	result := &setupOutput{BaseURL: base, WebURL: base}
	return reportSetup(a, result, executeSetup(ctx, a, base, getenv, result), out, errOut)
}

// reportSetup prints the result and says how the run ended. With --json it always prints one JSON object.
func reportSetup(a setupArgs, result *setupOutput, runErr error, out, errOut io.Writer) int {
	if runErr != nil {
		result.Error, result.Code = setupErrorMessage(runErr), codeStepFailed
		if ce, ok := errors.AsType[*codedError](runErr); ok {
			result.Code = ce.code
		}
	}
	switch {
	case a.json:
		printSetupJSON(result, out)
	case result.Admin.ID != "":
		printSetupText(result, out)
	}
	for _, w := range result.Warnings {
		say(errOut, "setup: warning: %s\n", w)
	}
	if runErr == nil {
		return exitOK
	}
	say(errOut, "setup: %s\n", result.Error)
	if result.Admin.ID != "" {
		say(errOut, "The steps before it were done and are listed above; they are not undone.\n")
	}
	if result.Code == codeInvalidInput && !a.json {
		say(errOut, "%s\n", setupUsage)
	}
	return exitFailed
}

// setupErrorMessage is the line that says why setup stopped.
func setupErrorMessage(err error) string {
	var ce *codedError
	if errors.As(err, &ce) && ce.code == codeAlreadySetUp {
		return "the instance is already set up (it has a user). Nothing was changed."
	}
	return errorLine(err)
}

// isAlreadySetUp reports whether err is the refusal of a setup on an instance that has a user.
func isAlreadySetUp(err error) bool {
	var de *apierr.Error
	return errors.As(err, &de) && de.Code == apierr.AlreadySetUp
}

// setupFailureOut is the JSON object of a setup that created nothing.
type setupFailureOut struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func printSetupJSON(result *setupOutput, out io.Writer) {
	var b []byte
	var err error
	if result.Admin.ID == "" {
		b, err = json.MarshalIndent(setupFailureOut{Error: result.Error, Code: result.Code}, "", "  ")
	} else {
		b, err = json.MarshalIndent(result, "", "  ")
	}
	if err != nil {
		say(out, "{\"error\":%q,\"code\":%q}\n", err.Error(), codeStepFailed)
		return
	}
	say(out, "%s\n", b)
}

func printSetupText(r *setupOutput, out io.Writer) {
	say(out, "web url          %s\n", r.WebURL)
	say(out, "admin email      %s\n", r.Admin.Email)
	say(out, "admin password   %s\n", r.Admin.Password)
	if r.Organization.ID != "" {
		say(out, "organization     %s (%s) %s\n", r.Organization.Name, r.Organization.Slug, r.Organization.ID)
	}
	if r.Project.ID != "" {
		say(out, "project          %s (%s) %s\n", r.Project.Name, r.Project.Slug, r.Project.ID)
	}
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
	if r.Hint != "" {
		say(out, "%s\n", r.Hint)
	}
}
