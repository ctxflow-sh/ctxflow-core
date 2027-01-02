package sso

import "strings"

// emailDomain is the stored form of the domain of an email; ok is false for one no organization can own.
func emailDomain(email string) (string, bool) {
	_, domain, ok := strings.CutLast(email, "@")
	if !ok {
		return "", false
	}
	return normalizeDomain(domain)
}

// coveringDomains are the domains whose verification covers domain: itself and its parents down to two labels, the
// most specific first.
func coveringDomains(domain string) []string {
	labels := strings.Split(domain, ".")
	out := make([]string, 0, len(labels))
	for i := 0; i+2 <= len(labels); i++ {
		out = append(out, strings.Join(labels[i:], "."))
	}
	return out
}
