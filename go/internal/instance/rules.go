package instance

import "math"

const secondsPerHour = 3600

// IngestHealth is the result of the ingest check: ages and booleans only, never tenant data.
type IngestHealth struct {
	// Status is off (check disabled), empty (nothing ingested yet), fresh or stale.
	Status string
	Stale  bool
	// AgeSeconds is the seconds since the newest ingested event of the deployment; nil when there is none.
	AgeSeconds *int64
	// StaleAfterHours is the configured threshold; nil when the check is off.
	StaleAfterHours *float64
}

// ingestHealthOf compares the age of the newest ledger event (nil for none) with the threshold (nil: check off).
func ingestHealthOf(hours *float64, age *float64) IngestHealth {
	switch {
	case hours == nil:
		return IngestHealth{Status: "off"}
	case age == nil:
		return IngestHealth{Status: "empty", StaleAfterHours: hours}
	}
	stale := *age > *hours*secondsPerHour
	seconds := int64(math.Max(0, math.Round(*age)))
	status := "fresh"
	if stale {
		status = "stale"
	}
	return IngestHealth{Status: status, Stale: stale, AgeSeconds: &seconds, StaleAfterHours: hours}
}
