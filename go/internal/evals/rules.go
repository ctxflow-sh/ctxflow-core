// Package evals is the evaluations module: the score fields of a project, the scores of its traces, and the evaluators
// with which a language model scores turns in runs.
package evals

// The value types of a score field. A field keeps its type for good.
const (
	TypeNumber = "number" // 0 to 1, 1 is best
	TypeLike   = "like"   // like (1) or dislike (0)
	TypeText   = "text"   // free text
)

// The targets a field applies to: one answer (a trace, or a part of it) or a whole conversation. A field keeps its
// target for good.
const (
	AppliesAnswer       = "answer"
	AppliesConversation = "conversation"
)

// maxNameLength is the longest field name, in characters.
const maxNameLength = 80

// The messages of the errors of the fields.
const (
	projectNotFoundMessage = "Project not found"
	fieldNotFoundMessage   = "Score field not found"
	nameTakenMessage       = "A field with this name already exists"
	nothingToChange        = "Nothing to change"
)

// defaultFields are the fields every new project starts with, in the order they are listed.
var defaultFields = []struct{ name, valueType, appliesTo, description string }{
	{"rating", TypeLike, AppliesAnswer, "Was the answer good?"},
	{"correctness", TypeNumber, AppliesAnswer, "Is the answer true?"},
	{"groundedness", TypeNumber, AppliesAnswer, "Does the context support the answer?"},
	{"notes", TypeText, AppliesAnswer, "Anything the team should know"},
	{"resolved", TypeLike, AppliesConversation, "Did the conversation solve what the user asked for?"},
}
