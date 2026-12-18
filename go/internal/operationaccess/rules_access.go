package operationaccess

import (
	"regexp"
	"strings"
)

// Access is whether an operation reads or writes.
type Access string

// The values of Access, as `span.app_access` stores them.
const (
	Read    Access = "read"
	Write   Access = "write"
	Unknown Access = "unknown"
)

// Basis is what decided an access (the UI says "by method" for BasisMethod).
type Basis string

// The values of Basis, as `span.app_access_basis` stores them.
const (
	BasisDeclared Basis = "declared"
	BasisGraphQL  Basis = "graphql"
	BasisMethod   Basis = "method"
	BasisNone     Basis = "none"
)

// Protocol is the kind of call.
type Protocol string

// The protocols of a call.
const (
	HTTP Protocol = "http"
	DB   Protocol = "db"
	MCP  Protocol = "mcp"
)

// ParseDeclaredOperation is the declared operation when the value is one of `read`, `write`, `update` or `delete`,
// else "".
func ParseDeclaredOperation(value string) string {
	switch value {
	case "read", "write", "update", "delete":
		return value
	}
	return ""
}

func accessOfDeclared(declared string) Access {
	if declared == "read" {
		return Read
	}
	return Write
}

// ParseGraphQLType is the GraphQL operation type when it is one of the three, else "".
func ParseGraphQLType(value string) string {
	switch value {
	case "query", "mutation", "subscription":
		return value
	}
	return ""
}

func accessOfGraphQLType(t string) Access {
	if t == "mutation" {
		return Write
	}
	return Read
}

// The safe methods of RFC 9110 section 9.2.1, plus QUERY, and the methods that write.
var (
	httpRead  = set("GET", "HEAD", "OPTIONS", "TRACE", "QUERY")
	httpWrite = set("POST", "PUT", "PATCH", "DELETE")
)

func set(members ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(members))
	for _, s := range members {
		m[s] = struct{}{}
	}
	return m
}

func in(m map[string]struct{}, key string) bool {
	_, ok := m[key]
	return ok
}

// NormalizeHTTPMethod is the HTTP method as shown: upper case when it is a known method, as received otherwise.
func NormalizeHTTPMethod(method string) string {
	upper := toUpperJS(method)
	if in(httpRead, upper) || in(httpWrite, upper) || upper == "CONNECT" {
		return upper
	}
	return method
}

// toUpperJS is String.prototype.toUpperCase for the text of a method or a verb. The full mapping of a few letters
// that expand to several (`ß` to `SS`) is not applied: no HTTP method or database verb has one.
func toUpperJS(s string) string { return strings.ToUpper(s) }

func accessOfHTTPMethod(method string) Access {
	if method == "" {
		return Unknown
	}
	upper := toUpperJS(method)
	if in(httpRead, upper) {
		return Read
	}
	if in(httpWrite, upper) {
		return Write
	}
	return Unknown
}

var (
	dbRead  = set("SELECT", "FIND", "GET", "SCAN", "QUERY", "COUNT", "AGGREGATE")
	dbWrite = set("INSERT", "UPDATE", "DELETE", "MERGE", "UPSERT", "REPLACE", "SET", "DEL", "TRUNCATE", "CREATE", "ALTER", "DROP")
	// spaces is the `\s` of JavaScript, which is wider than the one of Go.
	spaces = regexp.MustCompile(`[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+`)
)

// DBVerb is the verb of a `db.operation.name`: the first word that is in the verb table (`BATCH INSERT` gives
// `INSERT`), else the first word, upper case. "" for an empty value.
func DBVerb(operation string) string {
	words := spaces.Split(toUpperJS(JSTrim(operation)), -1)
	first := words[0]
	if first == "" {
		return ""
	}
	for _, w := range words {
		if in(dbRead, w) || in(dbWrite, w) {
			return w
		}
	}
	return first
}

func accessOfDBVerb(verb string) Access {
	if in(dbRead, verb) {
		return Read
	}
	if in(dbWrite, verb) {
		return Write
	}
	return Unknown
}

var (
	mcpClientRead = set("resources/read", "resources/list", "resources/templates/list", "prompts/get", "prompts/list",
		"tools/list", "completion/complete", "initialize", "ping", "server/discover", "subscriptions/listen")
	mcpClientWrite = set("resources/subscribe", "resources/unsubscribe", "logging/setLevel")
	mcpServerRead  = set("roots/list", "ping")
	mcpProtocol    = set("initialize", "ping", "logging/setLevel", "tools/list", "prompts/list", "resources/list",
		"resources/templates/list", "roots/list", "server/discover", "subscriptions/listen")
)

func accessOfMCPMethod(method string) Access {
	if method == "" {
		return Unknown
	}
	if in(mcpClientRead, method) || in(mcpServerRead, method) {
		return Read
	}
	if in(mcpClientWrite, method) {
		return Write
	}
	return Unknown
}

// IsMCPProtocolMethod is true for an MCP protocol method: `notifications/*` and the methods of the protocol.
func IsMCPProtocolMethod(method string) bool {
	return method != "" && (in(mcpProtocol, method) || strings.HasPrefix(method, "notifications/"))
}

// Input decides the access of one operation. Declared, GraphQLType and Method are "" when absent.
type Input struct {
	Protocol    Protocol
	Declared    string
	GraphQLType string
	// Method is the HTTP method, the database verb (see DBVerb) or the MCP method, as the draft stores it.
	Method string
}

// Derive is the access of an operation and what decided it: declared on its span, else GraphQL type, else method or
// verb, else unknown (basis none).
func Derive(input Input) (Access, Basis) {
	if input.Declared != "" {
		return accessOfDeclared(input.Declared), BasisDeclared
	}
	if input.GraphQLType != "" {
		return accessOfGraphQLType(input.GraphQLType), BasisGraphQL
	}
	var access Access
	switch input.Protocol {
	case HTTP:
		access = accessOfHTTPMethod(input.Method)
	case DB:
		access = accessOfDBVerb(input.Method)
	default:
		access = accessOfMCPMethod(input.Method)
	}
	if access == Unknown {
		return access, BasisNone
	}
	return access, BasisMethod
}
