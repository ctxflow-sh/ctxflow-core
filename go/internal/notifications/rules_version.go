package notifications

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/versioncheck"
)

// versionNotification is the notification of the running version of the server, at most one: a security advisory comes
// before the end of support, and that before a newer release.
func versionNotification(s versioncheck.Status) (Notification, bool) {
	if s.CheckedAt == nil {
		return Notification{}, false
	}
	var kind, title, body string
	var actions []Action
	switch {
	case len(s.Advisories) > 0:
		kind, title, body, actions = securityNotice(s)
	case s.Unsupported:
		kind, title = KindVersionUnsupported, "Version "+s.CurrentVersion+" is no longer supported"
		next := "a newer version"
		if s.Latest != nil {
			next = s.Latest.Version
		}
		body, actions = "Upgrade to "+next+" to keep getting fixes.", releaseActions(s)
	case s.Outdated && s.Latest != nil:
		kind, title = KindVersionOutdated, "ctxflow "+s.Latest.Version+" is available"
		body, actions = "This server runs "+s.CurrentVersion+".", releaseActions(s)
	default:
		return Notification{}, false
	}
	since := *s.CheckedAt
	if s.Latest != nil {
		since = s.Latest.PublishedAt
	}
	n := condition(kind, versionKey(kind, s), Scope{}, since.In(time.UTC))
	n.Title, n.Body, n.Actions = title, body, actions
	return n, true
}

// securityNotice words the advisories of s, which has at least one, the worst first.
func securityNotice(s versioncheck.Status) (kind, title, body string, actions []Action) {
	worst := s.Advisories[0]
	kind = KindVersionAdvisory
	if worst.Severity == "high" || worst.Severity == "critical" {
		kind = KindVersionSecurity
	}
	fixed := worst.FixedIn
	if s.Latest != nil {
		fixed = s.Latest.Version
	}
	body = fmt.Sprintf("This server runs %s, which has a known %s severity vulnerability.", s.CurrentVersion, worst.Severity)
	if count := len(s.Advisories); count > 1 {
		body = fmt.Sprintf("This server runs %s, which has %d known vulnerabilities, the worst of %s severity.",
			s.CurrentVersion, count, worst.Severity)
	}
	return kind, "Security update: upgrade to " + fixed, body,
		append(actionsOf("View advisory", worst.URL), upgradeAction(s))
}

// releaseActions are the notes of the latest release, when one is known, and the upgrade guide.
func releaseActions(s versioncheck.Status) []Action {
	notes := []Action{}
	if s.Latest != nil {
		notes = actionsOf("Release notes", s.Latest.NotesURL)
	}
	return append(notes, upgradeAction(s))
}

func upgradeAction(s versioncheck.Status) Action {
	return Action{Label: "Upgrade guide", Href: s.UpgradeURL}
}

// versionKey holds the latest release and the set of advisories, so a change of either is a new notification, whatever
// their order. It is hashed: the hub's texts can be longer than a ref may be.
func versionKey(kind string, s versioncheck.Status) string {
	latest := ""
	if s.Latest != nil {
		latest = s.Latest.Version
	}
	advisories := slices.Clone(s.Advisories)
	slices.SortFunc(advisories, func(a, b versioncheck.Advisory) int {
		return cmp.Or(cmp.Compare(a.Severity, b.Severity), cmp.Compare(a.FixedIn, b.FixedIn), cmp.Compare(a.URL, b.URL))
	})
	about := sha256.Sum256(fmt.Appendf(nil, "%q %q", latest, slices.Compact(advisories)))
	return kind + ":" + hex.EncodeToString(about[:])
}
