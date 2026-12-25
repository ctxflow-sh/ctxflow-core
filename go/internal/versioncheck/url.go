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

// hubName is how a log names the hub: its URL without the user name and password.
func hubName(hub url.URL) string {
	hub.User = nil
	return hub.String()
}
