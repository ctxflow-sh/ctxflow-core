// Package sso is the single sign-on of an organization: its OpenID Connect connection and the email domains it has
// proved to own. The configuration API and the sign-in are enterprise code.
package sso

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

const (
	// maxDomains is how many domains an organization may hold.
	maxDomains = 20
	// tokenLength is the length of a verification token.
	tokenLength = 32

	maxDomainLength = 253
	maxLabelLength  = 63

	txtPrefix      = "_ctxflow-verification."
	txtValuePrefix = "ctxflow-verification="
)

// The messages of the errors of single sign-on.
const (
	connectionNotFoundMessage = "Single sign-on connection not found"
	domainNotFoundMessage     = "Domain not found"
	domainExistsMessage       = "This organization already has the domain"
	tooManyDomainsMessage     = "This organization has the maximum number of domains"

	secretRequired  = "Enter the client secret to create the connection or to change its issuer or client ID"
	valueRequired   = "Must not be empty"
	valueHasControl = "Must not contain control characters"
	issuerInvalid   = "Enter an https URL without credentials, query or fragment"
)

// The request fields an issue is reported on.
const (
	fieldIssuer       = "issuer"
	fieldClientID     = "clientId"
	fieldClientSecret = "clientSecret"
)

// publicDomains are mail providers: nobody may claim their addresses.
var publicDomains = []string{
	"aol.com", "gmail.com", "gmx.com", "googlemail.com", "hotmail.com", "icloud.com", "live.com", "outlook.com",
	"proton.me", "protonmail.com", "yahoo.com",
}

// normalizeDomain is the stored form of a domain: lower case, punycode, no final dot. ok is false for what is not a
// registrable host name (an IP address, a URL, a host with a port, a bare public suffix or a single label).
func normalizeDomain(raw string) (domain string, ok bool) {
	domain, err := idna.Lookup.ToASCII(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if err != nil || len(domain) > maxDomainLength || !isHostName(domain) {
		return "", false
	}
	if _, err := publicsuffix.EffectiveTLDPlusOne(domain); err != nil {
		return "", false
	}
	return domain, true
}

// isHostName reports whether domain is two or more DNS labels, the last one not a number (as in an IPv4 address).
func isHostName(domain string) bool {
	labels := strings.Split(domain, ".")
	if len(labels) < 2 || strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return false
	}
	return !slices.ContainsFunc(labels, func(label string) bool { return !isLabel(label) })
}

// isLabel reports whether label is letters, digits and inner hyphens.
func isLabel(label string) bool {
	if label == "" || len(label) > maxLabelLength || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	return strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") == ""
}

// lastLabels is the last two labels of a stored domain.
func lastLabels(domain string) string {
	labels := strings.Split(domain, ".")
	return strings.Join(labels[max(len(labels)-2, 0):], ".")
}

// isPublicDomain reports whether domain belongs to a public mail provider.
func isPublicDomain(domain string) bool {
	return slices.ContainsFunc(publicDomains, func(public string) bool {
		return domain == public || strings.HasSuffix(domain, "."+public)
	})
}

// txtName is the DNS name of the verification record of a domain.
func txtName(domain string) string { return txtPrefix + domain }

// txtValue is what the record must say.
func txtValue(token string) string { return txtValuePrefix + token }

// checkValue refuses an empty value of a connection and one with control characters.
func checkValue(value, field string) error {
	if value == "" {
		return apierr.NewInvalid(valueRequired, field)
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return apierr.NewInvalid(valueHasControl, field)
	}
	return nil
}
