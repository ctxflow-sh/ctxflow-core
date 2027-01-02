// Command ctxflow is the ctxflow core server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	_ "time/tzdata" // the analytics rules load time zones by name; a slim image has no zoneinfo

	"github.com/ctxflow-sh/ctxflow-core/go/internal/alerts"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/analytics"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/apikeys"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/cli"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/credentials"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/demoagent"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/environments"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/envkeys"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/erasure"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/export"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/instance"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/jobclaim"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/llmconnections"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/mcp"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/notifications"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/oauth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/organizations"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/config"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/dnstxt"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/hub"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/logging"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/migrate"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projection"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projects"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/prompts"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/purge"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/records"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/retention"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spa"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/sso"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/testbuild"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/versioncheck"
)

// shutdownGrace is the whole budget of a stop: from the signal, the HTTP server, the jobs, the background work, the
// last writes and the database pool must be done within it.
const shutdownGrace = 25 * time.Second

// httpGrace is the part of the budget in-flight requests get; the rest is for the drain. flushReserve is the end of the
// drain kept for the last writes, after the background work is cancelled.
const (
	httpGrace    = shutdownGrace * 3 / 5
	flushReserve = 2 * time.Second
)

// stopClock knows when the stop signal came, and so when the budget ends.
type stopClock struct{ at atomic.Int64 }

func newStopClock(ctx context.Context) *stopClock {
	c := &stopClock{}
	context.AfterFunc(ctx, func() { c.at.Store(time.Now().UnixNano()) })
	return c
}

// deadline is the end of the budget; before any signal (a failed start) it counts from now.
func (c *stopClock) deadline() time.Time {
	if at := c.at.Load(); at != 0 {
		return time.Unix(0, at).Add(shutdownGrace)
	}
	return time.Now().Add(shutdownGrace)
}

// closePool closes the pool, but not past the end of the budget: a connection a stuck task holds would block Close.
func closePool(logger *slog.Logger, pool *db.Pool, clock *stopClock) {
	done := make(chan struct{})
	go func() {
		pool.Close()
		close(done)
	}()
	timer := time.NewTimer(time.Until(clock.deadline()))
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		logger.Warn("the database pool did not close within the shutdown budget")
	}
}

// devVersion is the version of a build that was given none.
const devVersion = "0.0.0-dev"

// version is the version of this build; a release build sets it with -ldflags "-X main.version=...".
var version = devVersion

func main() {
	os.Exit(run(os.Args[1:]))
}

// onSignalShutdown logs the shutdown once ctx is done unless finished is set, and then calls stop, so that a second
// signal kills the process instead of waiting for the drain.
func onSignalShutdown(ctx context.Context, logger *slog.Logger, stop func(), finished *atomic.Bool) {
	context.AfterFunc(ctx, func() {
		if !finished.Load() {
			logger.Info("shutting down")
		}
		stop()
	})
}

// runClient runs a command of the API client (help, completion and version too). It needs no database, no configuration
// of the server and no logger.
func runClient(args []string) int {
	return cli.Run(context.Background(), cli.Program{
		Version: version, Usage: usage(), Reserved: commandNames(),
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv,
	}, args)
}

func run(args []string) int {
	cmd, ok := findCommand(args)
	if !ok {
		return runClient(args)
	}
	// Before the logger, the configuration and the database: help needs none of them.
	if cmd.wantsHelp(args[1:]) {
		say(os.Stdout, "%s\n", cmd.help)
		return 0
	}
	logOut := os.Stdout
	if cmd.logsToStderr {
		logOut = os.Stderr
	}
	logger := logging.New(logOut, os.Stderr, slog.LevelInfo)
	args, ok = cmd.parse(args[1:])
	if !ok {
		fmt.Fprintln(os.Stderr, usage())
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// finished is set before the deferred stop runs, so that a normal exit does not log a shutdown.
	var finished atomic.Bool
	defer finished.Store(true)
	onSignalShutdown(ctx, logger, stop, &finished)

	if !cmd.requestLimits {
		ctx = txmode.Background(ctx)
	}
	status, err := cmd.run(ctx, logger, args)
	if err != nil {
		logger.Error("command failed", "command", cmd.name, "error", err.Error())
		if errors.Is(err, jobs.ErrUnknown) {
			return 2
		}
		return 1
	}
	return status
}

func serve(ctx context.Context, logger *slog.Logger) error {
	cfg, err := config.LoadServe()
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	if err := semconv.Validate(); err != nil {
		return err
	}
	st, err := loadSettings(cfg, logger)
	if err != nil {
		return err
	}
	versioncheck.LogStart(logger, st.versions, len(st.license.InstanceAdmins) == 0)
	if err := upgradeSchema(ctx, logger, os.Getenv, os.Stdout); errors.Is(err, errStoppedInUpgrade) {
		return nil
	} else if err != nil {
		return err
	}
	pool, err := db.Open(ctx, db.Config{URL: cfg.DatabaseURL, StatementTimeout: cfg.StatementTimeout()})
	if err != nil {
		return err
	}
	clock := newStopClock(ctx)
	defer closePool(logger, pool, clock)
	if err := verifySchema(ctx, logger, cfg.DatabaseURL); err != nil {
		return err
	}
	a, err := assemble(ctx, logger, cfg, st, pool, false)
	if err != nil {
		return err
	}
	defer closePool(logger, a.alerts.pool, clock)
	a.licenses.InstallEnvCert(txmode.Background(ctx))
	a.licenses.StartEnvActivation(txmode.Background(ctx))

	return listenAndServe(ctx, logger, cfg, a, clock)
}

// assembly is the server built by assemble: the contract layer, the HTTP handler and what the serve loop drives.
type assembly struct {
	contract *api.API
	handler  http.Handler
	licenses *license.Service
	// prices holds the list prices of the models.
	prices  *modelprices.Catalog
	trigger *jobclaim.Trigger
	// executions works the queue of the background executions (platform/runs).
	executions *runs.Runner
	purger     *purge.Service
	ingester   *ingest.Service
	alerts     alerting
	// bg tracks the work that outlives a request or a tick (activation, ignored tallies, kicked rebuilds and purges).
	bg *background.Group
}

// settings is the configuration of the modules that is read from the environment, parsed and checked.
type settings struct {
	instance instance.Config
	license  license.Config
	accounts auth.AccountsConfig
	mailer   *mail.Mailer
	oauth    oauth.Config
	versions versioncheck.Config
}

// loadSettings parses the configuration of the modules. serve calls it before it opens the database, so a bad
// configuration fails before any connection.
func loadSettings(cfg config.Serve, logger *slog.Logger) (settings, error) {
	var st settings
	var err error
	st.instance, err = instance.LoadConfig(os.Getenv)
	if err != nil {
		return settings{}, fmt.Errorf("invalid configuration:\n%w", err)
	}
	if st.instance.DemoAgentWarning != "" {
		logger.Warn("demo-agent: " + st.instance.DemoAgentWarning)
	}
	st.license, err = license.ConfigFromEnv(os.Getenv)
	if err != nil {
		return settings{}, fmt.Errorf("invalid configuration:\n%w", err)
	}
	if st.license.Warning != "" {
		logger.Warn("license: " + st.license.Warning)
	}
	st.license.TrustedIPHeader = cfg.TrustedIPHeader
	st.license.AuthSecret, st.license.BaseURL, st.license.Version = cfg.AuthSecret, cfg.BaseURL, version
	st.license.InstanceAdmins = auth.InstanceAdmins(cfg.InstanceAdmins)

	st.accounts, st.mailer, err = accountSettings(cfg, logger)
	if err != nil {
		return settings{}, fmt.Errorf("invalid configuration:\n%w", err)
	}

	st.oauth, err = oauth.ParseEnv(os.LookupEnv)
	if err != nil {
		return settings{}, fmt.Errorf("invalid configuration:\n%w", err)
	}
	st.oauth.ConfirmEmail = st.mailer.Configured()

	st.versions, err = versionSettings()
	if err != nil {
		return settings{}, fmt.Errorf("invalid configuration:\n%w", err)
	}
	return st, nil
}

// assemble builds every module on pool and registers its operations. With offline set it makes no database call
// (the role check and the OAuth key preparation are skipped), which is how `ctxflow openapi` builds the document.
func assemble(ctx context.Context, logger *slog.Logger, cfg config.Serve, st settings, pool *db.Pool, offline bool) (*assembly, error) {
	authCfg := auth.Config{Secret: cfg.AuthSecret, BaseURL: cfg.BaseURL, TrustedIPHeader: cfg.TrustedIPHeader, InstanceAdmins: cfg.InstanceAdmins, OAuthOff: !st.oauth.Enabled}
	authenticator := auth.NewAuthenticator(auth.NewService(pool), authCfg)
	webApp := newWebApp(cfg, logger, offline)
	oauthID := oauth.NewIdentity(cfg.BaseURL)
	contract := api.New(api.Config{
		Auth: authenticator, Logger: logger, Version: version, Fallback: webApp,
		Challenge: bearerChallenge(st.oauth.Enabled, oauthID, false),
	})
	bg := &background.Group{}
	licenses := license.NewService(pool, st.license, logger, bg)
	meter := limits.NewService(pool, licenses, logger)
	var demoClient *demoagent.Client // one for every module, so they share the cached health
	if st.instance.DemoAgent != nil {
		demoClient = demoagent.NewClient(*st.instance.DemoAgent, logger)
	}
	instances := instance.NewService(instance.NewRepo(pool), st.instance, licenses, meter, demoClient, logger)
	if !offline {
		if err := instances.AssertAppRole(txmode.Background(ctx)); err != nil {
			return nil, err
		}
	}
	instance.Register(contract, instances)
	license.Register(contract, licenses)
	admins := auth.InstanceAdmins(cfg.InstanceAdmins)
	upgradeMode, err := projection.ParseUpgradeMode(os.Getenv(projection.UpgradeModeVar))
	if err != nil {
		return nil, fmt.Errorf("invalid configuration:\n%w", err)
	}
	versions := versioncheck.NewService(pool, st.versions, logger)
	notices := notifications.NewService(pool, notifications.Sources{
		Usage: instances, License: licenses, Rebuild: instances, Version: versions, ManualRebuild: upgradeMode == projection.UpgradeManual,
		IsAdmin: func(email string, verified bool) bool { return auth.IsInstanceAdmin(admins, email, verified) },
	})
	notifications.Register(contract, notices)
	runner := jobs.New(pool, logger)
	trigger := jobclaim.NewTrigger(ctx, pool, runner, bg, logger, cfg.JobsEnabled())
	executions, err := newExecutions(ctx, pool, bg, logger, cfg, offline)
	if err != nil {
		return nil, err
	}
	priceList, err := newPriceList(ctx, cfg, bg, logger, offline)
	if err != nil {
		return nil, err
	}
	activity := func() {
		trigger.Kick()
		executions.Activity()
		priceList.Activity()
	}
	authenticator.SetActivity(activity)
	tenancy, err := registerTenancy(ctx, logger, contract, pool, runner, licenses, bg)
	if err != nil {
		return nil, err
	}
	models := llmconnections.NewService(pool,
		llmconnections.Config{AuthSecret: cfg.AuthSecret, AllowPrivate: cfg.PrivateModelEndpointsAllowed()}, meter)
	llmconnections.Register(contract, models)
	modelprices.Register(contract, modelprices.NewService(pool, licenses, priceList))
	promptService := prompts.NewService(pool)
	prompts.Register(contract, promptService)
	prompts.RegisterDownload(contract, promptService, apikeys.NewService(pool), bg, logger)
	purger := tenancy.purger
	ingester, err := registerIngest(ctx, logger, upgradeMode, contract, pool, runner, instances, meter, purger, tenancy.evals, bg, activity)
	if err != nil {
		return nil, err
	}
	accounts := auth.NewAccounts(pool, st.accounts, st.mailer, purger, bg, logger)
	auth.RegisterRoutes(contract, accounts, authenticator, authCfg)
	oauthSvc, err := registerOAuth(ctx, contract, pool, runner, cfg, st.oauth, authenticator, logger, offline)
	if err != nil {
		return nil, err
	}
	authenticator.SetBearerResolver(oauthSvc.ResolveOAuthBearer)
	if err := versions.RegisterJob(runner); err != nil {
		return nil, err
	}
	orgs := organizations.NewService(pool, licenses, st.mailer, cfg.BaseURL, logger)
	organizations.RegisterAuth(contract, orgs, authenticator, logger)
	organizations.Register(contract, orgs, purger)
	serviceKeyMaxDays, err := credentials.ParseServiceMaxDays(cfg.ServiceKeyMaxDays)
	if err != nil {
		return nil, fmt.Errorf("invalid configuration:\n%w", err)
	}
	credentialService := credentials.NewService(pool, logger, serviceKeyMaxDays, st.mailer.Configured())
	credentials.Register(contract, credentialService)
	views, alerted, err := registerViews(ctx, contract, viewDeps{
		pool: pool, scores: tenancy.evals, models: models, books: modelprices.Books{List: priceList},
		executions: executions, licenses: licenses, notices: notices, logger: logger,
		channels: alerts.Channels{
			Config: alertChannelConfig(cfg.AuthSecret, cfg.PrivateWebhooksAllowed()), Mailer: st.mailer, Meter: meter,
			BaseURL: cfg.BaseURL,
		},
	}, cfg.DatabaseURL, offline)
	if err != nil {
		return nil, err
	}
	tenancy.evals.WithTraceTurns(views)
	export.Register(contract, export.NewService(pool), meter, logger)
	demoagent.Register(contract, demoagent.NewService(pool, demoClient, demoagent.Deps{
		Projects: tenancy.projects, IngestKeys: tenancy.keys, ServiceKeys: credentialService, Ingester: ingester, HardCaps: meter,
	}, logger))
	traces := trace.NewService(pool, tenancy.evals)
	trace.Register(contract, traces)
	evals.RegisterQueues(contract, evals.NewQueueService(tenancy.evals, traces, conversationTurns{views}))
	webApp.WithTurns(trace.NewTurnResolver(authenticator, traces))
	ledgerService := ledger.NewService(pool).WithVerifyDeadline(cfg.StatementTimeout())
	verifications, err := ledger.NewVerifications(ledgerService, executions, notices)
	if err != nil {
		return nil, err
	}
	ledger.Register(contract, ledgerService, meter, verifications)
	records.Register(contract, records.NewService(pool))
	accounts.SetSSO(func(ctx context.Context) (bool, error) { return sso.HasVerifiedDomain(ctx, pool) })
	setTXT := registerEnterprise(contract, licenses.Gate(), pool, cfg, logger, accounts, orgs)
	mcp.Register(contract, mcp.Config{Version: version, Challenge: bearerChallenge(st.oauth.Enabled, oauthID, true)})
	testbuild.Register(contract, testbuild.Hooks{
		RunJob:        func(ctx context.Context, name string) (json.RawMessage, error) { return runTask(ctx, runner, name) },
		PurgeIdle:     purger.WhenIdle,
		CIMDDocument:  oauthSvc.RegisterTestDocument,
		RevokeConsent: oauthSvc.RevokeConsent,
		Entitler:      licenses,
		Gate:          licenses.Gate(),
		AlertReads:    alerted.groupReads,
		SetTXT:        setTXT,
		RunExecution: func(ctx context.Context, kind string, tenantID, projectID, environmentID string, input json.RawMessage) (json.RawMessage, error) {
			return runExecution(ctx, executions, kind, runs.EnvironmentScope(tenantID, projectID, environmentID), input)
		},
	})
	apiHandler, err := contract.Handler()
	if err != nil {
		return nil, fmt.Errorf("build the API: %w", err)
	}
	return &assembly{contract: contract, handler: webApp.Wrap(auth.Middleware(authCfg, apiHandler)), licenses: licenses, prices: priceList, trigger: trigger, executions: executions, purger: purger, ingester: ingester, alerts: alerted, bg: bg}, nil
}

// registerEnterprise declares the operations of the enterprise code; the gate of the core decides on every request
// whether they answer. It returns what sets the DNS records of the test build (nil otherwise).
func registerEnterprise(contract *api.API, gate license.Gate, pool *db.Pool, cfg config.Serve, logger *slog.Logger,
	accounts sso.Accounts, members sso.Members,
) func(name string, values []string) {
	resolver, setTXT := testbuild.TXTSeam(dnstxt.System{})
	settings := sso.NewService(pool, sso.Config{
		AuthSecret: cfg.AuthSecret, BaseURL: cfg.BaseURL, PrivateIDP: cfg.SSOPrivateIDPAllowed(),
		TrustedIPHeader: cfg.TrustedIPHeader,
	}, resolver, logger)
	sso.Register(contract, gate, settings)
	sso.RegisterSignIn(contract, gate, sso.NewSignIn(settings, accounts, members))
	return setTXT
}

// listenAndServe serves the handler of a; activity starts the background jobs, so none runs before the listener is open
// (a port in use stops the process before any sweep runs). On any return, runCtx ends first (deferred last), so drain
// does not wait on a server that is still open.
func listenAndServe(ctx context.Context, logger *slog.Logger, cfg config.Serve, a *assembly, clock *stopClock) error {
	runCtx, stop := context.WithCancel(ctx)
	defer func() { drain(logger, a, clock.deadline()) }()
	defer stop()

	ready := func(addr net.Addr) {
		logger.Info("server listening", "addr", addr.String())
		if !cfg.JobsEnabled() {
			logger.Info("background jobs are off (CTXFLOW_JOBS=off)")
		}
		// An upgrade leaves chains to rebuild: that work does not wait for the first request.
		a.trigger.RunAtStart(projection.JobName)
		a.executions.Boot()
		// A list that is already old does not wait for the first request either.
		a.prices.Activity()
		a.bg.Go(func() { a.trigger.WarnMissingRows(txmode.Background(runCtx)) })
	}
	if err := httpserver.Run(runCtx, cfg.Addr(), a.handler, httpGrace, ready); err != nil {
		var cut *httpserver.CutError
		if !errors.As(err, &cut) {
			return err
		}
		// A stop signal ended the grace with requests open: they were cut. That is a normal stop.
		logger.Warn("shutdown grace ended with requests still open; they were cut", "open", cut.Open)
	}
	logger.Info("server stopped")
	return nil
}

// newWebApp is the web app the server answers with; a server that has none says so.
func newWebApp(cfg config.Serve, logger *slog.Logger, offline bool) *spa.Handler {
	webApp := spa.New(spa.Files(cfg.SPADir))
	if !offline && !webApp.HasApp() {
		logger.Warn("no web app: the binary was built without `make spa` and CTXFLOW_SPA_DIR is not set; every page answers 404, the API works")
	}
	return webApp
}

// newPriceList loads the list prices the process has; it does not call the hub. The offline build has none.
func newPriceList(ctx context.Context, cfg config.Serve, bg *background.Group, logger *slog.Logger, offline bool) (*modelprices.Catalog, error) {
	if offline {
		return nil, nil
	}
	client, err := hub.New(cfg.HubURL)
	if err != nil {
		return nil, fmt.Errorf("invalid configuration:\n%w", err)
	}
	list := modelprices.NewCatalog(ctx, client, modelprices.DefaultCatalogConfig(cfg.PriceListFile, cfg.PriceListDays()), bg, logger)
	list.Load()
	return list, nil
}

// registerIngest declares the ingest operations, with the span projection in the append transaction, the rebuild
// status and the retention and erasure operations (they need the projection). The hard cap comes from the effective limits (license or environment).
func registerIngest(ctx context.Context, logger *slog.Logger, mode projection.UpgradeMode, contract *api.API, pool *db.Pool, runner *jobs.Runner, instances *instance.Service, meter *limits.Service, purger *purge.Service, scorer ingest.Scorer, bg *background.Group, activity func()) (*ingest.Service, error) {
	ingestLimits, err := ingest.ParseLimits(os.Getenv)
	if err != nil {
		return nil, fmt.Errorf("invalid configuration:\n%w", err)
	}
	projections := projection.NewService(pool, logger)
	if err := registerProjection(ctx, logger, mode, instances, runner, projections, bg); err != nil {
		return nil, err
	}
	service := ingest.NewService(pool, ledger.NewService(pool), spantext.NewService(pool), scorer, ingest.HardCapFunc(meter.HardCap), logger, bg, projections.Hook)
	handler := ingest.NewHandler(service, apikeys.NewService(pool), ingestLimits, logger)
	handler.SetActivity(activity)
	handler.Register(contract)
	return service, registerRetention(logger, contract, pool, runner, projections, purger)
}

// registerRetention registers the sweeps of what has expired (text, ledger) and the end-user erasure, which the purge
// sweep runs first. The search of the erasure needs a TurnLabeler from the trace reader; until one is wired it answers
// with an error.
func registerRetention(logger *slog.Logger, contract *api.API, pool *db.Pool, runner *jobs.Runner, projections *projection.Service, purger *purge.Service) error {
	if _, err := retention.NewService(pool, runner, logger); err != nil {
		return err
	}
	erasures := erasure.NewService(pool, projections, analytics.TurnLabeler{}, logger)
	purger.BeforeSweep(erasures.SweepReport)
	erasure.Register(contract, erasures)
	return nil
}

// errSkipped means the task did not run because another process holds its lock.
var errSkipped = errors.New("task skipped: another process is running it")

// runExecution runs an execution of a kind to its end, outside the queue, and returns it as JSON: the test route. An
// empty tenant is the scope of the instance.
func runExecution(ctx context.Context, executions *runs.Runner, kind string, scope runs.Scope, input json.RawMessage) (json.RawMessage, error) {
	if scope.TenantID == "" {
		scope = runs.InstanceScope()
	}
	ex, err := executions.RunNow(ctx, kind, scope, input, "")
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(ex)
	if err != nil {
		return nil, fmt.Errorf("encode execution: %w", err)
	}
	return out, nil
}

// runTask runs a job now and returns what it reported (the `purge:sweep` report includes the erasures).
func runTask(ctx context.Context, runner *jobs.Runner, name string) (json.RawMessage, error) {
	outcome, report, err := runner.RunReport(ctx, name)
	if err == nil && outcome == jobs.Skipped {
		err = errSkipped
	}
	return report, err
}

// drain waits, until the end of the shutdown budget, for the tracked background work (a job run that activity or a purge
// "delete now" started, a kicked rebuild, a license call, an ignored tally in flight), and then writes the ignored
// tallies still pending. The background work is cancelled flushReserve before the end, so the last writes have time. It
// runs after the server stopped and before the pool closes.
func drain(logger *slog.Logger, a *assembly, deadline time.Time) {
	waitCtx, cancelWait := context.WithDeadline(context.Background(), deadline.Add(-flushReserve))
	defer cancelWait()
	if err := a.bg.Wait(waitCtx); err != nil {
		logger.Warn("background work was still running at shutdown; cancelling it", "error", err.Error())
		a.bg.Cancel()
		settle, cancelSettle := context.WithTimeout(context.Background(), time.Second)
		_ = a.bg.Wait(settle) // the tasks end as their context does; what is left is left to the process exit
		cancelSettle()
	}
	flushCtx, cancelFlush := context.WithDeadline(context.Background(), deadline)
	defer cancelFlush()
	a.ingester.Flush(flushCtx)
}

// registerProjection plugs the rebuild into the instance status. The background rebuild is an on-demand job of the runner
// (activity does not claim it), unless CTXFLOW_UPGRADE_MODE is manual (then `ctxflow sweep span:rebuild` or `ctxflow span
// rebuild` does it). The process runs it once at start (Trigger.RunAtStart, skipped by CTXFLOW_JOBS=off). The status
// request kicks it when chains are pending: that catches chains an older instance appended after the start run, while
// old and new versions overlap in a rolling deploy.
func registerProjection(ctx context.Context, logger *slog.Logger, mode projection.UpgradeMode, instances *instance.Service, runner *jobs.Runner, projections *projection.Service, bg *background.Group) error {
	kicker := projection.NewKicker(ctx, bg, func(ctx context.Context) error {
		_, err := runner.Run(ctx, projection.JobName)
		return err
	}, logger)
	kick := func() {}
	if mode != projection.UpgradeManual {
		if err := projections.RegisterJob(runner); err != nil {
			return err
		}
		kick = kicker.Kick
	}
	instances.OnRebuildPending(kick)
	return nil
}

// runsSweepName is the name `ctxflow sweep` gives to the queue of background executions.
const runsSweepName = "runs"

// sweepRuns builds the runner of the background executions for the sweep command, with every kind registered.
func sweepRuns(ctx context.Context, pool, alertPool *db.Pool, logger *slog.Logger, cfg config.Sweep) (*runs.Runner, error) {
	executions, err := runs.NewRunner(ctx, pool, &background.Group{}, logger, runs.Config{})
	if err != nil {
		return nil, err
	}
	if err := registerCleanups(executions, cfg.JobsHistoryDays); err != nil {
		return nil, err
	}
	// A step of a verification and a rule that fires only write their notice, so the notifications need no sources here.
	notices := notifications.NewService(pool, notifications.Sources{})
	if _, err := ledger.NewVerifications(ledger.NewService(pool), executions, notices); err != nil {
		return nil, err
	}
	if err := alerts.RegisterEvaluation(executions, newAlertEvaluator(alertPool, notices, cfg.BaseURL, logger)); err != nil {
		return nil, err
	}
	if cfg.AuthSecret == "" {
		return executions, nil
	}
	if err := sweepDelivery(executions, pool, alertPool, cfg, logger); err != nil {
		return nil, err
	}
	models := llmconnections.NewService(pool, llmconnections.Config{
		AuthSecret: cfg.AuthSecret, AllowPrivate: cfg.AllowPrivateModelEndpoints == "1",
	}, nil)
	// The steps of a run read no limit, so the services need no entitlements here.
	scores := evals.NewService(pool, nil)
	judge, err := evals.NewJudge(scores, analytics.NewService(pool, scores, modelprices.Books{}), models, executions, logger)
	if err != nil {
		return nil, err
	}
	judge.FromCommand()
	return executions, nil
}

// sweep runs the named jobs (all of them when none is named) once, with the same lock as the in-process runner, for an
// external scheduler. A job another process is running is skipped, which is not a failure.
func sweep(ctx context.Context, logger *slog.Logger, names []string) error {
	cfg, err := config.LoadSweep()
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	pool, err := db.Open(ctx, db.Config{URL: cfg.DatabaseURL})
	if err != nil {
		return err
	}
	defer pool.Close()
	runner := jobs.New(pool, logger)
	purger, err := purge.NewService(ctx, pool, runner, &background.Group{}, logger)
	if err != nil {
		return err
	}
	projections := projection.NewService(pool, logger)
	purger.BeforeSweep(erasure.NewService(pool, projections, analytics.TurnLabeler{}, logger).SweepReport)
	if err := projections.RegisterJob(runner); err != nil {
		return err
	}
	alertPool, err := openAlertPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer alertPool.Close()
	executions, err := sweepRuns(ctx, pool, alertPool, logger, cfg)
	if err != nil {
		return err
	}
	if _, err := retention.NewService(pool, runner, logger); err != nil {
		return err
	}
	oauthCfg, err := oauth.ParseEnv(os.LookupEnv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	if err := oauth.NewService(pool, oauthCfg, oauth.Identity{}, "", nil, logger).RegisterJob(runner); err != nil {
		return err
	}
	versions, err := versionSettings()
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	if err := versioncheck.NewService(pool, versions, logger).RegisterJob(runner); err != nil {
		return err
	}
	return sweepNamed(ctx, runner, executions, names)
}

// sweepNamed runs the named jobs (all when none is named) and the queue of background executions, which has the name
// "runs": it works what is due.
func sweepNamed(ctx context.Context, runner *jobs.Runner, executions *runs.Runner, names []string) error {
	// "runs" names the background executions (internal/platform/runs): it works the queue of what is due.
	all := len(names) == 0
	if all {
		names = runner.Names()
	}
	var errs []error
	for _, name := range names {
		if name == runsSweepName {
			continue
		}
		if _, err := runner.Run(ctx, name); err != nil {
			errs = append(errs, err)
		}
	}
	if all || slices.Contains(names, runsSweepName) {
		errs = append(errs, executions.Sweep(ctx))
	}
	return errors.Join(errs...)
}

// registerOAuth builds the OAuth server, mounts its routes and registers its sweep job.
func registerOAuth(ctx context.Context, contract *api.API, pool *db.Pool, runner *jobs.Runner, cfg config.Serve, oauthCfg oauth.Config, sessions oauth.Sessions, logger *slog.Logger, offline bool) (*oauth.Service, error) {
	svc := oauth.NewService(pool, oauthCfg, oauth.NewIdentity(cfg.BaseURL), cfg.AuthSecret, oauth.NewFetcher(), logger)
	if oauthCfg.Enabled && !offline {
		if err := svc.Prepare(ctx); err != nil {
			return nil, err
		}
	}
	oauth.Register(contract, svc, sessions, logger)
	return svc, svc.RegisterJob(runner)
}

// versionSettings is the configuration of the version check of this build.
func versionSettings() (versioncheck.Config, error) {
	hub, err := license.HubFromEnv(os.Getenv)
	if err != nil {
		return versioncheck.Config{}, err
	}
	return versioncheck.ConfigFromEnv(os.Getenv, hub, version, devVersion)
}

// tenancy is what registerTenancy built and other modules use: the purge service (which also runs the sweep), the
// projects and the ingest keys of the environments.
type tenancy struct {
	purger   *purge.Service
	projects *projects.Service
	keys     *envkeys.Service
	evals    *evals.Service
}

// registerCleanups registers the daily clean-ups: the history of executions and the notifications past keeping.
func registerCleanups(executions *runs.Runner, historyDays int) error {
	if _, err := runs.RegisterHistory(executions, historyDays); err != nil {
		return err
	}
	if err := notifications.RegisterPurge(executions); err != nil {
		return err
	}
	return alerts.RegisterPurge(executions)
}

// newExecutions is the runner of the background executions of the server, with its daily clean-ups.
func newExecutions(ctx context.Context, pool *db.Pool, bg *background.Group, logger *slog.Logger, cfg config.Serve, offline bool) (*runs.Runner, error) {
	executions, err := runs.NewRunner(ctx, pool, bg, logger, runs.Config{Enabled: cfg.JobsEnabled()})
	if err != nil || offline { // the offline build has no configuration: it registers no kind
		return executions, err
	}
	return executions, registerCleanups(executions, cfg.JobsHistoryDays)
}

// registerReads declares the analytics reads on the contract, and the evaluator runs, which read the turns they judge
// through them, with their background kind on the runner.
func registerReads(contract *api.API, pool *db.Pool, scores *evals.Service, models evals.Models, executions *runs.Runner, books modelprices.Books, logger *slog.Logger) (*analytics.Service, error) {
	reads := analytics.NewService(pool, scores, books)
	analytics.Register(contract, reads)
	judge, err := evals.NewJudge(scores, reads, models, executions, logger)
	if err != nil {
		return nil, err
	}
	evals.RegisterJudge(contract, judge)
	return reads, nil
}

// registerTenancy declares the operations of projects, environments and their ingest keys.
func registerTenancy(ctx context.Context, logger *slog.Logger, contract *api.API, pool *db.Pool, runner *jobs.Runner, ent *license.Service, bg *background.Group) (tenancy, error) {
	ledgerRetention, err := config.LedgerRetentionFromEnv(os.Getenv)
	if err != nil {
		return tenancy{}, err
	}
	purger, err := purge.NewService(ctx, pool, runner, bg, logger)
	if err != nil {
		return tenancy{}, err
	}
	evalService := evals.NewService(pool, ent)
	projectService := projects.NewService(pool, ent, purger, evalService, ledgerRetention)
	keyService := envkeys.NewService(pool)
	projects.Register(contract, projectService)
	environments.Register(contract, environments.NewService(pool, ent, purger, ledgerRetention))
	envkeys.Register(contract, keyService)
	evals.Register(contract, evalService)
	return tenancy{purger: purger, projects: projectService, keys: keyService, evals: evalService}, nil
}

// accountSettings reads the sign-in, sign-up and mail settings and refuses an invalid combination.
func accountSettings(cfg config.Serve, logger *slog.Logger) (auth.AccountsConfig, *mail.Mailer, error) {
	mailer, mailErr := mail.New(cfg.Mail, logger)
	if mailErr != nil {
		return auth.AccountsConfig{}, nil, mailErr
	}
	// Mail only matters for the default: an explicit list never reads the mail configuration.
	methods, methodsErr := auth.ParseMethods(cfg.AuthMethods, strings.TrimSpace(cfg.AuthMethods) == "" && mailer.Configured())
	signup, signupErr := auth.ParseSignupMode(cfg.Signup)
	if err := errors.Join(methodsErr, signupErr); err != nil {
		return auth.AccountsConfig{}, nil, err
	}
	if err := mailer.Check(methods.Has(auth.MethodMagicLink)); err != nil {
		return auth.AccountsConfig{}, nil, err
	}
	social := map[string]auth.OAuthCredentials{}
	if cfg.GoogleClientID != "" && cfg.GoogleClientSecret != "" {
		social["google"] = auth.OAuthCredentials{ClientID: cfg.GoogleClientID, ClientSecret: cfg.GoogleClientSecret}
	}
	if cfg.GitHubClientID != "" && cfg.GitHubClientSecret != "" {
		social["github"] = auth.OAuthCredentials{ClientID: cfg.GitHubClientID, ClientSecret: cfg.GitHubClientSecret}
	}
	return auth.AccountsConfig{BaseURL: cfg.BaseURL, Methods: methods, Signup: signup, Admins: auth.InstanceAdmins(cfg.InstanceAdmins), Social: social}, mailer, nil
}

// verifySchema refuses to start on a database behind the build. A database that cannot be reached does not stop the
// start: health answers 503 until it is back.
func verifySchema(ctx context.Context, logger *slog.Logger, url string) error {
	sqlDB, err := migrate.Open(url)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }() // read-only check: nothing to report on close
	ahead, err := migrate.Verify(ctx, sqlDB)
	switch {
	case errors.Is(err, migrate.ErrSchema):
		return err
	case err != nil:
		logger.Warn("schema version not checked", "error", err.Error())
	case ahead:
		logger.Warn("the database schema is newer than this build")
	}
	return nil
}

// bearerChallenge is the WWW-Authenticate value of a 401 on the MCP endpoint (onMCP) or on the API: an access token was
// sent when the bearer has the shape of one.
func bearerChallenge(enabled bool, id oauth.Identity, onMCP bool) func(r *http.Request) string {
	return func(r *http.Request) string {
		secret, ok := auth.BearerSecret(r.Header.Get("Authorization"))
		return oauth.Challenge(enabled, id, onMCP, ok && auth.LooksLikeJWT(secret))
	}
}
