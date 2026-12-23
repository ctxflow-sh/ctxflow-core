package versioncheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"unicode/utf8"
)

// The bounds of an answer.
const (
	maxAdvisories   = 50
	maxStringLength = 2048
	// maxPublishedAt is 9999-12-31T23:59:59Z, the last time the API can write.
	maxPublishedAt = 253402300799
)

// semVer is the grammar of SemVer 2.0 (semver.org), with no `v` prefix.
var semVer = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)` +
	`(-(0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(\.(0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*)?` +
	`(\+[0-9a-zA-Z-]+(\.[0-9a-zA-Z-]+)*)?$`)

// httpsLink is an https URL with a host, without spaces or control characters.
var httpsLink = regexp.MustCompile(`^https://[^/?#\s\p{C}]+([/?#][^\s\p{C}]*)?$`)

// severities are the levels of an advisory.
var severities = []string{"low", "medium", "high", "critical"}

// answer is the answer of the license server, as received and as stored.
type answer struct {
	Latest       *release   `json:"latest"`
	Outdated     *bool      `json:"outdated"`
	Supported    *bool      `json:"supported"`
	MinSupported *string    `json:"min_supported"`
	Advisories   []advisory `json:"advisories"`
}

type release struct {
	Version string `json:"version"`
	// PublishedAt is in epoch seconds.
	PublishedAt *int64 `json:"published_at"`
	NotesURL    string `json:"notes_url"`
}

type advisory struct {
	Severity string `json:"severity"`
	FixedIn  string `json:"fixed_in"`
	URL      string `json:"advisory_url"`
}

// parseAnswer reads and checks a 200. Fields it does not know are ignored; anything else that does not match the
// contract refuses the whole answer.
func parseAnswer(body []byte) (answer, error) {
	var fields map[string]json.RawMessage
	var a answer
	err := json.Unmarshal(body, &fields)
	if err == nil {
		err = json.Unmarshal(body, &a)
	}
	if err != nil {
		return answer{}, fmt.Errorf("not the JSON of an answer: %w", err)
	}
	for _, name := range []string{"latest", "outdated", "supported", "min_supported", "advisories"} {
		if _, ok := fields[name]; !ok {
			return answer{}, fmt.Errorf("%s is missing", name)
		}
	}
	return a, a.check()
}

func (a answer) check() error {
	if a.Advisories == nil || len(a.Advisories) > maxAdvisories {
		return fmt.Errorf("advisories must be a list of at most %d", maxAdvisories)
	}
	var errs []error
	if a.Latest != nil {
		errs = append(errs, a.Latest.check())
	}
	if a.MinSupported != nil {
		errs = append(errs, checkVersion("min_supported", *a.MinSupported))
	}
	for _, adv := range a.Advisories {
		errs = append(errs, adv.check())
	}
	return errors.Join(errs...)
}

func (r release) check() error {
	if r.PublishedAt == nil || *r.PublishedAt < 0 || *r.PublishedAt > maxPublishedAt {
		return errors.New("latest.published_at is not a time")
	}
	return errors.Join(checkVersion("latest.version", r.Version), checkLink("latest.notes_url", r.NotesURL))
}

func (a advisory) check() error {
	if !slices.Contains(severities, a.Severity) {
		return errors.New("severity is not known")
	}
	return errors.Join(checkVersion("fixed_in", a.FixedIn), checkLink("advisory_url", a.URL))
}

func checkVersion(name, v string) error {
	if utf8.RuneCountInString(v) > maxStringLength || !semVer.MatchString(v) {
		return fmt.Errorf("%s is not a SemVer version", name)
	}
	return nil
}

// checkLink accepts an https URL: the web app shows it as a link.
func checkLink(name, raw string) error {
	if utf8.RuneCountInString(raw) > maxStringLength || !httpsLink.MatchString(raw) {
		return fmt.Errorf("%s is not an https URL", name)
	}
	return nil
}

// upgradeURL is the upgrade guide of the release latest, or of the main branch when latest is empty.
func upgradeURL(latest string) string {
	ref := "main"
	if latest != "" {
		ref = "v" + latest
	}
	return "https://github.com/ctxflow-sh/ctxflow-core/blob/" + ref + "/deploy/README.md#upgrade"
}
