package versioncheck

import (
	"fmt"
	"log/slog"
	"net/url"
	"strings"
)

// switchVar is the variable that turns the version check on (the default) or off.
const switchVar = "CTXFLOW_VERSION_CHECK"

// Config is what the version check is built with.
type Config struct {
	// Off is true when CTXFLOW_VERSION_CHECK is off.
	Off bool
	// Version is the version of this build.
	Version string
	// Unversioned is true for a build that was given no version: there is nothing to ask about.
	Unversioned bool
	// Hub is the ctxflow hub that is asked, without a final slash.
	Hub url.URL
}

// Enabled is true when this instance asks the hub about its version.
func (c Config) Enabled() bool { return !c.Off && !c.Unversioned }

// ConfigFromEnv reads the configuration of the version check through getenv. hub is the ctxflow hub this
// instance talks to, version the version of this build and noVersion the value it has when the build was given none.
func ConfigFromEnv(getenv func(string) string, hub url.URL, version, noVersion string) (Config, error) {
	cfg := Config{Version: version, Hub: hub}
	switch raw := strings.TrimSpace(getenv(switchVar)); raw {
	case "", "on":
	case "off":
		cfg.Off = true
	default:
		return Config{}, fmt.Errorf("%s must be on or off, got %q", switchVar, raw)
	}
	if v := testVersion(getenv); v != "" {
		cfg.Version = v
	}
	cfg.Unversioned = cfg.Version == "" || cfg.Version == noVersion
	return cfg, nil
}

// LogStart writes, once at start, whether the check is on, what it sends, to which hub and how to turn it off.
// noAdmins is true when the instance has no administrator, who are the only ones that see the result.
func LogStart(log *slog.Logger, cfg Config, noAdmins bool) {
	switch {
	case cfg.Off:
		log.Info("version check is off (" + switchVar + "=off): nothing is sent")
		return
	case cfg.Unversioned:
		log.Info("version check is off: this build has no version, nothing is sent")
		return
	}
	log.Info("version check is on: at most once a day it sends the version of this build and a random id of this instance; set "+
		switchVar+"=off to turn it off", "hub", hubName(cfg.Hub), "version", cfg.Version)
	if noAdmins {
		log.Warn("version check: CTXFLOW_INSTANCE_ADMINS is empty, so nobody will see the notice")
	}
}
