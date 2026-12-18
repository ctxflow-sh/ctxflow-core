package projection

import (
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/operationaccess"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The `app_*` columns: an HTTP, database or MCP call the span makes (client span) or the request it serves (server
// span). Never content: no query text, no URL query, no header, no argument. Reads only the canonical
// `ctxflow.call.*` attributes (and `ctxflow.call.status`, which the compatibility table sets from `error.type`). A
// span that is a model call (`ctxflow.llm.operation`) is not a call it makes. Nothing is read from the span name. A
// database span is a call only with an operation or a target; an HTTP span with only a response status code has no
// protocol, so it is not a call either. The reference is server/trace/app-call.ts and request.ts.

// appColumns are the `app_*` columns of `span`.
type appColumns struct {
	AppProtocol       *string `json:"app_protocol"`
	AppOperation      *string `json:"app_operation"`
	AppHost           *string `json:"app_host"`
	AppPort           *int    `json:"app_port"`
	AppTarget         *string `json:"app_target"`
	AppTargetTemplate *string `json:"app_target_template"`
	AppSystem         *string `json:"app_system"`
	AppStatusCode     *int    `json:"app_status_code"`
	AppAccess         *string `json:"app_access"`
	AppScheme         *string `json:"app_scheme"`
	AppSide           *string `json:"app_side"`
	AppTemplateDerive *bool   `json:"app_template_derived"`
	AppServer         *string `json:"app_server"`
	AppDeclaredOp     *string `json:"app_declared_op"`
	AppAccessBasis    *string `json:"app_access_basis"`
	AppProtocolCall   *bool   `json:"app_protocol_call"`
	AppGraphqlType    *string `json:"app_graphql_type"`
	AppStatus         *string `json:"app_status"`
	AppAdapter        *string `json:"app_adapter"`
}

// structure is what the unpackers read of a span besides its attributes: the structure the OTLP envelope gives.
type structure struct {
	traceID string
	spanID  string
	// kind is the OTLP SpanKind: UNSPECIFIED 0, INTERNAL 1, SERVER 2, CLIENT 3.
	kind int
	// statusCode is the OTLP status code: UNSET 0, OK 1, ERROR 2.
	statusCode int
	// serviceName is the `service.name` of the resource.
	serviceName *string
	// isModelCall says the span is a model call (`ctxflow.llm.operation`): not a call it makes.
	isModelCall bool
}

const (
	kindUnspecified = 0
	kindInternal    = 1
	kindServer      = 2
	kindClient      = 3

	mcpToolsCall = "tools/call"
	// maxTarget is the longest route or path kept.
	maxTarget = 1024
)

// serverToClientMethods are the MCP requests a server sends to a client: the address of the span is not the server's.
var serverToClientMethods = set("sampling/createMessage", "roots/list", "elicitation/create")

func set(members ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(members))
	for _, s := range members {
		m[s] = struct{}{}
	}
	return m
}

// call is one call of the span, before it becomes columns.
type call struct {
	protocol        string
	side            string
	operation       *string
	scheme          *string
	host            *string
	port            *int
	target          *string
	targetTemplate  *string
	templateDerived bool
	system          *string
	serverName      *string
	statusCode      *int
	status          string
	declaredOp      *string
	graphqlType     *string
	access          operationaccess.Access
	accessBasis     operationaccess.Basis
	protocolCall    bool
	pairID          *string
}

// first is the non-empty string attribute of the first key that has one.
func first(a *Attributes, keys ...string) *string {
	for _, key := range keys {
		if v, ok := a.text(key); ok {
			return &v
		}
	}
	return nil
}

// portOf is a TCP port from the first key that holds an integer from 0 to 65535.
func portOf(a *Attributes, key string) *int {
	if n, ok := a.number(key); ok && isSafeInteger(n) && n >= 0 && n <= 65535 {
		return ptrx.To(int(n))
	}
	return nil
}

// mcpPairID is the id that pairs the client and server sides of an MCP call (`<mcp session id>:<json-rpc id>`).
func mcpPairID(a *Attributes) *string { return first(a, semconv.CallPairID) }

func sideOf(kind int) string {
	if kind == kindServer {
		return "server"
	}
	return "client"
}

// serverOf is the server of the call: declared (`ctxflow.call.server`), else named by the span (a server span) or its
// address.
func serverOf(a *Attributes, s structure) *string {
	if declared := first(a, semconv.CallServer); declared != nil {
		return declared
	}
	var service *string
	if s.serviceName != nil && *s.serviceName != "" {
		service = s.serviceName
	}
	return mcpServerName(sideOf(s.kind), service, first(a, semconv.CallHost), portOf(a, semconv.CallPort))
}

// mcpToolServer is the name of the MCP server of a `tools/call` span: a server span names itself, a client span
// names the address it called, and a span that tells nothing is "Unknown server". Nil when the span is not a
// `tools/call`.
func mcpToolServer(a *Attributes, s structure) *string {
	protocol, operation := first(a, semconv.CallProtocol), first(a, semconv.CallOperation)
	if protocol == nil || *protocol != "mcp" || operation == nil || *operation != mcpToolsCall {
		return nil
	}
	if server := serverOf(a, s); server != nil {
		return server
	}
	return ptrx.To(unknownMCPServer)
}

// declaredOf is the declared operation and the own GraphQL type of the span, valid values only.
func declaredOf(a *Attributes) (declaredOp, graphqlType string) {
	declaredOp = operationaccess.ParseDeclaredOperation(valueOf(first(a, semconv.DataOperation)))
	graphqlType = operationaccess.ParseGraphQLType(valueOf(first(a, semconv.CallGraphqlType)))
	return declaredOp, graphqlType
}

func valueOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func statusOfCall(failed bool) string {
	if failed {
		return "error"
	}
	return "ok"
}

// integerCode is a status code that is an integer from lo, as a column.
func integerCode(a *Attributes, lo int) *int {
	if n, ok := a.number(semconv.CallStatusCode); ok && isSafeInteger(n) && n >= float64(lo) {
		return ptrx.To(int(n))
	}
	return nil
}

func httpCall(a *Attributes, failed bool) call {
	var method *string
	if raw := first(a, semconv.CallOperation); raw != nil {
		method = ptrx.To(operationaccess.NormalizeHTTPMethod(*raw))
	}
	template := first(a, semconv.CallTargetTemplate)
	path := first(a, semconv.CallTarget)
	var target *string
	switch {
	case template != nil:
		target = nilIfEmpty(operationaccess.SafeTarget(*template))
	case path != nil:
		target = nilIfEmpty(operationaccess.SafeTarget(*path))
	}
	var derived *string
	if template == nil && target != nil {
		derived = ptrx.To(operationaccess.DeriveTemplate(*target))
	}
	// A path with no id in it is its own template: nothing was derived.
	derivedTemplate := derived != nil && (target == nil || *derived != *target)
	targetTemplate := target
	if template == nil {
		targetTemplate = derived
	}
	declaredOp, graphqlType := declaredOf(a)
	access, basis := operationaccess.Derive(operationaccess.Input{
		Protocol: operationaccess.HTTP, Declared: declaredOp, GraphQLType: graphqlType, Method: valueOf(method),
	})
	return call{
		protocol: "http", side: "client", operation: method, scheme: first(a, semconv.CallScheme),
		host: first(a, semconv.CallHost), port: portOf(a, semconv.CallPort), target: target, targetTemplate: targetTemplate,
		templateDerived: derivedTemplate, statusCode: integerCode(a, 0), status: statusOfCall(failed),
		declaredOp: nilIfEmpty(declaredOp), graphqlType: nilIfEmpty(graphqlType), access: access, accessBasis: basis,
	}
}

func dbCall(a *Attributes, failed bool) call {
	verb := nilIfEmpty(operationaccess.DBVerb(valueOf(first(a, semconv.CallOperation))))
	target := first(a, semconv.CallTarget)
	declaredOp, graphqlType := declaredOf(a)
	access, basis := operationaccess.Derive(operationaccess.Input{
		Protocol: operationaccess.DB, Declared: declaredOp, GraphQLType: graphqlType, Method: valueOf(verb),
	})
	return call{
		protocol: "db", side: "client", operation: verb, system: first(a, semconv.CallSystem), host: first(a, semconv.CallHost),
		port: portOf(a, semconv.CallPort),
		// A table needs no template: it is its own group key.
		target: target, targetTemplate: target, status: statusOfCall(failed),
		declaredOp: nilIfEmpty(declaredOp), graphqlType: nilIfEmpty(graphqlType), access: access, accessBasis: basis,
	}
}

// senderOf is the MCP server that sends a request to the client: the service of the CLIENT span, unless it is
// `unknown_service*`.
func senderOf(side string, service *string) *string {
	if side != "client" || service == nil || strings.HasPrefix(*service, "unknown_service") {
		return nil
	}
	return service
}

// mcpCall is an MCP call of any method but `tools/call` (that one is a tool call). The server is the `service.name`
// of a server span; a client span names its server by address.
func mcpCall(a *Attributes, s structure, method string, failed bool) call {
	side := sideOf(s.kind)
	var service *string
	if s.serviceName != nil && *s.serviceName != "" {
		service = s.serviceName
	}
	// A request the server makes to the client: the process that sends it (the CLIENT span) is the MCP server.
	var serverName *string
	if _, toClient := serverToClientMethods[method]; toClient {
		serverName = senderOf(side, service)
	} else {
		serverName = serverOf(a, s)
	}
	var target *string
	if resource := first(a, semconv.CallTarget); resource != nil {
		target = nilIfEmpty(operationaccess.SafeTarget(*resource))
	}
	declaredOp, graphqlType := declaredOf(a)
	access, basis := operationaccess.Derive(operationaccess.Input{
		Protocol: operationaccess.MCP, Declared: declaredOp, GraphQLType: graphqlType, Method: method,
	})
	return call{
		protocol: "mcp", side: side, pairID: mcpPairID(a), operation: &method, host: first(a, semconv.CallHost),
		port: portOf(a, semconv.CallPort), target: target, serverName: serverName, status: statusOfCall(failed),
		declaredOp: nilIfEmpty(declaredOp), graphqlType: nilIfEmpty(graphqlType), access: access, accessBasis: basis,
		protocolCall: operationaccess.IsMCPProtocolMethod(method),
	}
}

// isClientLike is true for the kinds of an HTTP or database client call: a SERVER span is a request received, not a
// call made.
func isClientLike(kind int) bool {
	return kind == kindClient || kind == kindInternal || kind == kindUnspecified
}

// callOf is the call the span makes, if it makes one.
func callOf(a *Attributes, s structure) *call {
	// `ctxflow.call.status` is `error` when the span carries `error.type` (a row of the otel-core dialect).
	status := first(a, semconv.CallStatus)
	failed := s.statusCode == statusCodeError || (status != nil && *status == "error")
	protocol, operation := first(a, semconv.CallProtocol), first(a, semconv.CallOperation)
	if protocol != nil && *protocol == "mcp" {
		if operation == nil || *operation == mcpToolsCall {
			return nil
		}
		c := mcpCall(a, s, *operation, failed)
		return &c
	}
	if !isClientLike(s.kind) || s.isModelCall || protocol == nil {
		return nil
	}
	switch *protocol {
	case "http":
		c := httpCall(a, failed)
		return &c
	case "db":
		// A database span is a call only when it asks something.
		if operation != nil || first(a, semconv.CallTarget) != nil {
			c := dbCall(a, failed)
			return &c
		}
	}
	return nil
}

// requestFacts are the safe facts of an incoming request, as stored in the `app_*` columns of `span`. For an MCP
// request target is the tool of a `tools/call`.
type requestFacts struct {
	protocol   *string
	operation  *string
	target     *string
	statusCode *int
}

// requestOf is what a SERVER span says about the request it serves, from the `ctxflow.call.*` attributes: the HTTP
// method, the route template (else the path, query and fragment cut off) and the status code; for an MCP server span
// the method and, for `tools/call`, the tool (`ctxflow.tool.name`; the span name is never read). Nothing else is
// read: no URL with its query, no header, no argument. Other span kinds give nothing.
func requestOf(kind string, a *Attributes) requestFacts {
	if kind != "server" {
		return requestFacts{}
	}
	protocol, method := a.textPtr(semconv.CallProtocol), a.textPtr(semconv.CallOperation)
	if protocol != nil && *protocol == "mcp" && method != nil {
		facts := requestFacts{protocol: ptrx.To("mcp"), operation: method}
		if *method == mcpToolsCall {
			facts.target = a.textPtr(semconv.CtxflowToolName)
		}
		return facts
	}
	if protocol == nil || *protocol != "http" || method == nil {
		return requestFacts{}
	}
	raw := a.textPtr(semconv.CallTargetTemplate)
	if raw == nil {
		raw = a.textPtr(semconv.CallTarget)
	}
	facts := requestFacts{protocol: ptrx.To("http"), operation: ptrx.To(sliceUTF16(operationaccess.ToUpperJS(*method), 16))}
	if raw != nil {
		if target := nilIfEmpty(operationaccess.SafeTarget(*raw)); target != nil {
			facts.target = ptrx.To(sliceUTF16(*target, maxTarget))
		}
	}
	if n, ok := a.number(semconv.CallStatusCode); ok && isSafeInteger(n) && n >= 100 && n <= 599 {
		facts.statusCode = ptrx.To(int(n))
	}
	return facts
}

// appColumnsOf are the `app_*` columns of the span, and the MCP pair id of the call. All null when the span says no
// call or request.
func appColumnsOf(a *Attributes, s structure) (columns appColumns, pairID *string) {
	c := callOf(a, s)
	request := requestOf(sideOf(s.kind), a)
	if c == nil {
		c = &call{}
	} else {
		columns.AppAccess = ptrx.To(string(c.access))
		columns.AppSide = ptrx.To(c.side)
		columns.AppTemplateDerive = &c.templateDerived
		columns.AppAccessBasis = ptrx.To(string(c.accessBasis))
		columns.AppProtocolCall = &c.protocolCall
		columns.AppStatus = ptrx.To(c.status)
		columns.AppDeclaredOp, columns.AppGraphqlType = c.declaredOp, c.graphqlType
		columns.AppScheme, columns.AppSystem = c.scheme, c.system
		columns.AppProtocol = ptrx.To(c.protocol)
	}
	pairID = c.pairID
	columns.AppOperation = firstOf(c.operation, request.operation)
	columns.AppHost, columns.AppPort = c.host, c.port
	columns.AppTarget = firstOf(c.target, request.target)
	columns.AppTargetTemplate = c.targetTemplate
	columns.AppServer = c.serverName
	if c.statusCode != nil {
		columns.AppStatusCode = c.statusCode
	} else {
		columns.AppStatusCode = request.statusCode
	}
	if columns.AppProtocol == nil {
		columns.AppProtocol = request.protocol
		// A request the span serves (`requestOf`) is a SERVER span.
		if request.protocol != nil {
			columns.AppSide = ptrx.To("server")
		}
	}
	if columns.AppGraphqlType == nil {
		columns.AppGraphqlType = nilIfEmpty(operationaccess.ParseGraphQLType(valueOf(first(a, semconv.CallGraphqlType))))
	}
	return columns, pairID
}

func firstOf(values ...*string) *string {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}
