package projects

import "time"

// Kinds of project.
const (
	KindStandard = "standard"
	KindDemo     = "demo"
)

// defaultTextRetentionDays is the days the text of a new project is kept.
const defaultTextRetentionDays = 30

// maxNameLength is the longest project name, in characters.
const maxNameLength = 80

// nothingToChange is the VALIDATION message of a settings patch with no field.
const nothingToChange = "Nothing to change"

// defaultEnvironments are the environments created with every project, in the order they are listed.
var defaultEnvironments = []struct{ name, slug string }{
	{"Development", "dev"},
	{"Staging", "staging"},
	{"Production", "prod"},
}

// newEnvironment is an environment of a new project.
type newEnvironment struct {
	name, slug string
	createdAt  time.Time
}

// environmentsOf are the default environments of a new project. Each gets its own creation time (base plus its index,
// in milliseconds), so the listing, ordered by creation, keeps this order.
func environmentsOf(base time.Time) []newEnvironment {
	out := make([]newEnvironment, len(defaultEnvironments))
	for i, e := range defaultEnvironments {
		out[i] = newEnvironment{name: e.name, slug: e.slug, createdAt: base.Add(time.Duration(i) * time.Millisecond)}
	}
	return out
}
