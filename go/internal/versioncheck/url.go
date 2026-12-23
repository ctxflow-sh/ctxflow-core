package versioncheck

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// maxPort is the last TCP port.
const maxPort = 65535

// usableLink is true for an https URL a person can follow and judge by its text: it parses, has a hostname, a valid port
// if any, no user info, and no space, control, format or backslash character.
func usableLink(raw string) bool {
	if strings.ContainsFunc(raw, func(r rune) bool { return r == '\\' || unicode.IsSpace(r) || unicode.Is(unicode.C, r) }) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if u.Port() == "" {
		return true
	}
	port, err := strconv.Atoi(u.Port())
	return err == nil && port > 0 && port <= maxPort
}

// printableServer is the license server URL as a log may show it: without user info, query or fragment. It is false
// when raw is not an http or https URL with a host, or may hold credentials elsewhere: no part of it is then shown.
func printableServer(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		strings.Contains(u.Path+u.RawQuery+u.Fragment, "@") {
		return "", false
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	return u.String(), true
}

// serverName is how a log names the license server.
func serverName(raw string) string {
	if name, ok := printableServer(raw); ok {
		return name
	}
	return "(not a valid http or https URL)"
}
