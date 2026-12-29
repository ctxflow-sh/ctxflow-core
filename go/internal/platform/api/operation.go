package api

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Audience says who an operation is for.
type Audience string

// The audiences. Only a public operation that is done reaches the public OpenAPI document.
const (
	AudiencePublic   Audience = "public"
	AudienceInternal Audience = "internal"
)

// Status is the release state of an operation.
type Status string

// The release states. A planned operation never reaches the public document.
const (
	StatusPlanned Status = "planned"
	StatusDone    Status = "done"
)

// Scope is what a public operation acts on.
type Scope string

// The scopes. A key limited to one project only reaches operations of project scope.
const (
	ScopeOrganization Scope = "organization"
	ScopeProject      Scope = "project"
	ScopeInstance     Scope = "instance"
)

// MCP says whether the MCP server exposes an operation as a tool.
type MCP struct {
	Expose bool
	// Description is extra text for the model when the summary does not tell which tool to pick.
	Description string
}

// Layout is how the command line writes the items of a list as text; the zero value is a table.
type Layout string

// LayoutBlocks is one block per item, with a field per line and long texts whole.
const LayoutBlocks Layout = "blocks"

// TextOutput declares the answer of an operation as the command line writes it for a person. The zero value leaves the
// choice to the command line.
type TextOutput struct {
	// Fields are the fields of an item of the list of the answer, in the order they are shown; a dot leads into an
	// object (duration.p95Ms).
	Fields []string
	Layout Layout
}

// Operation is the declaration of one route of the API: where it is, who it is for and what it
// may answer. Every field of the metadata is explicit, there are no defaults, so none is forgotten.
type Operation struct {
	// ID is the unique, stable camelCase name of the operation (it names the client method).
	ID     string
	Method string
	// Path is under the API prefix (/api/v1); {name} marks a path parameter.
	Path string
	// Tags are the groups of the OpenAPI document; at least one.
	Tags        []string
	Summary     string
	Description string
	// SuccessStatus is the HTTP status of a successful response; 200 when zero.
	SuccessStatus int
	// Deprecated marks the operation as deprecated in the document: it still works, a client should use another one.
	Deprecated bool
	// MaxBodyBytes caps the request body; zero keeps the default of 1 MiB. Over it, 413.
	MaxBodyBytes int64

	Audience Audience
	Status   Status
	// Scope is required for a public operation and must be empty for an internal one.
	Scope Scope
	// MCP is required for a public operation and must be nil for an internal one.
	MCP *MCP
	// LargeRead marks a response so big that validating its output costs as much as the read.
	LargeRead bool
	// Errors are the codes the handler may return, besides the ones its guard raises. VALIDATION
	// is added by the layer for an operation that has input.
	Errors []apierr.Code
	// Statuses are the statuses of the undefined errors a wire operation (RegisterWire) answers: the document lists
	// each one as the undefined error. It is empty for any other operation.
	Statuses []int
	// Destructive marks an operation that removes something or cannot be undone: the command line asks before it sends
	// it and MCP tools say so. Every public DELETE is one.
	Destructive bool
	// Text is how the command line shows the answer.
	Text TextOutput
}

// ProjectOperations builds the operations of one module that are public, released and of project scope, listed under
// tag. The MCP server does not expose them unless the caller says so.
func ProjectOperations(tag string) func(id, method, path, summary, description string, errs ...apierr.Code) Operation {
	return func(id, method, path, summary, description string, errs ...apierr.Code) Operation {
		return Operation{
			ID: id, Method: method, Path: path, Tags: []string{tag}, Summary: summary, Description: description,
			Audience: AudiencePublic, Status: StatusDone, Scope: ScopeProject, MCP: &MCP{Expose: false}, Errors: errs,
		}
	}
}

// AsDestructive is o marked as destructive.
func (o Operation) AsDestructive() Operation {
	o.Destructive = true
	return o
}

// Columns is o with the fields of its readable output as the columns of a table.
func (o Operation) Columns(fields ...string) Operation {
	o.Text = TextOutput{Fields: fields}
	return o
}

// Blocks is o with the fields of its readable output as one block per item.
func (o Operation) Blocks(fields ...string) Operation {
	o.Text = TextOutput{Fields: fields, Layout: LayoutBlocks}
	return o
}

// Info is the metadata of a registered operation, as the MCP server and tools read it at runtime.
type Info struct {
	ID          string
	Method      string
	Path        string // under the API prefix
	Tags        []string
	Summary     string
	Description string
	Audience    Audience
	Status      Status
	Scope       Scope
	MCP         *MCP
	LargeRead   bool
	Destructive bool
	// Guard is the kind of guard and Permissions what it requires.
	Guard       string
	Permissions map[string][]string
	// Errors are every code the operation can answer as defined, sorted.
	Errors []apierr.Code
}

var methods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// commandLineProblem says what is wrong in what the operation declares for the command line, empty when nothing is.
func (o Operation) commandLineProblem() string {
	switch {
	case o.Audience == AudiencePublic && o.Method == http.MethodDelete && !o.Destructive:
		return "a public DELETE is declared destructive"
	case o.Text.Layout != "" && o.Text.Layout != LayoutBlocks:
		return fmt.Sprintf("layout %q is not %q", o.Text.Layout, LayoutBlocks)
	case o.Text.Layout != "" && len(o.Text.Fields) == 0:
		return "a layout needs the fields it shows"
	}
	return ""
}

// validate panics when the declaration is not complete: registration happens at boot, so a wrong
// operation stops the process before it serves anything.
func (o Operation) validate() {
	fail := func(format string, args ...any) {
		panic(fmt.Sprintf("api: operation %q: %s", o.ID, fmt.Sprintf(format, args...)))
	}
	switch {
	case o.ID == "":
		panic("api: operation without an ID")
	case !slices.Contains(methods, o.Method):
		fail("method %q is not one of %v", o.Method, methods)
	case len(o.Path) == 0 || o.Path[0] != '/':
		fail("path %q must start with /", o.Path)
	case len(o.Tags) == 0:
		fail("needs at least one tag")
	case o.Summary == "":
		fail("needs a summary")
	case o.Status != StatusPlanned && o.Status != StatusDone:
		fail("status %q is not planned or done", o.Status)
	}
	switch o.Audience {
	case AudiencePublic:
		if !slices.Contains([]Scope{ScopeOrganization, ScopeProject, ScopeInstance}, o.Scope) {
			fail("a public operation needs a scope")
		}
		if o.MCP == nil {
			fail("a public operation declares mcp explicitly, with expose true or false")
		}
	case AudienceInternal:
		if o.Scope != "" || o.MCP != nil {
			fail("an internal operation declares neither scope nor mcp")
		}
	default:
		fail("audience %q is not public or internal", o.Audience)
	}
	if problem := o.commandLineProblem(); problem != "" {
		fail("%s", problem)
	}
	for _, code := range o.Errors {
		if !apierr.Declarable(code) {
			fail("error code %q is not in the catalogue", code)
		}
	}
}
