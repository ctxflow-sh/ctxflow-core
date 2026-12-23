package versioncheck

import (
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/licenseserver"
)

// SwitchVar is the variable that turns the version check on (the default) or off.
const SwitchVar = "CTXFLOW_VERSION_CHECK"

// Config is what the version check is built with.
type Config struct {
	// Off is true when CTXFLOW_VERSION_CHECK is off.
	Off bool
	// Version is the version of this build.
	Version string
	// Unversioned is true for a build that was given no version: there is nothing to ask about.
	Unversioned bool
	// ServerURL is the license server that is asked.
	ServerURL string
}

// Enabled is true when this instance asks the license server about its version.
func (c Config) Enabled() bool { return !c.Off && !c.Unversioned }

// ConfigFromEnv reads the configuration of the version check through getenv. version is the version of this build and
// noVersion the value it has when the build was given none.
func ConfigFromEnv(getenv func(string) string, version, noVersion string) (Config, error) {
	cfg := Config{Version: version, ServerURL: strings.TrimSpace(getenv("CTXFLOW_LICENSE_SERVER_URL"))}
	switch raw := strings.TrimSpace(getenv(SwitchVar)); raw {
	case "", "on":
	case "off":
		cfg.Off = true
	default:
		return Config{}, fmt.Errorf("%s must be on or off, got %q", SwitchVar, raw)
	}
	if v := testVersion(getenv); v != "" {
		cfg.Version = v
	}
	cfg.Unversioned = cfg.Version == "" || cfg.Version == noVersion
	if cfg.ServerURL == "" {
		cfg.ServerURL = licenseserver.PublicURL
	}
	return cfg, nil
}

// LogStart writes, once at start, whether the check is on, what it sends, to which server and how to turn it off.
// noAdmins is true when the instance has no administrator, who are the only ones that see the result.
func LogStart(log *slog.Logger, cfg Config, noAdmins bool) {
	server := cfg.ServerURL
	if u, err := url.Parse(server); err == nil {
		server = u.Redacted()
	}
	switch {
	case cfg.Off:
		log.Info("version check is off (" + SwitchVar + "=off): nothing is sent")
		return
	case cfg.Unversioned:
		log.Info("version check is off: this build has no version, nothing is sent")
		return
	}
	log.Info("version check is on: at most once a day it sends the version of this build and a random id of this instance; set "+
		SwitchVar+"=off to turn it off", "server", server, "version", cfg.Version)
	if noAdmins {
		log.Warn("version check: CTXFLOW_INSTANCE_ADMINS is empty, so nobody will see the notice")
	}
}
