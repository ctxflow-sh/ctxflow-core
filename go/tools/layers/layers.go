// Package layers is the analyzer that enforces the layers and the SQL rules of the Go core. The rules are
// listed in go/ARCHITECTURE.md ("Enforced rules"); golangci-lint runs it as a module plugin (see
// .custom-gcl.yml in go/).
//
// The role of a file is its name: repo*.go, service*.go, rules*.go, http*.go and the sqlc output *_sqlc.go.
// Test files are not analyzed. Files behind build constraints are only seen when the linter runs with the tag
// (CI also runs with -tags testbuild); tools/quality rejects any other constraint.
package layers

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// Analyzer reports the violations of the layer and SQL rules.
var Analyzer = &analysis.Analyzer{
	Name: "layers",
	Doc:  "enforces the file roles, the SQL doors and the import boundaries of the Go core",
	Run:  run,
}

// module is the module path of the Go core; every package under it is covered.
var module = "github.com/ctxflow-sh/ctxflow-core/go"

func init() {
	Analyzer.Flags.StringVar(&module, "module", module, "module path of the Go core")
}

type role int

const (
	roleOther role = iota
	roleRepo
	roleService
	roleRules
	roleHTTP
	roleSQLC
)

var roleNames = []struct {
	re   *regexp.Regexp
	role role
}{
	{regexp.MustCompile(`^repo(_[^.]*)?\.go$`), roleRepo},
	{regexp.MustCompile(`^service(_[^.]*)?\.go$`), roleService},
	{regexp.MustCompile(`^rules(_[^.]*)?\.go$`), roleRules},
	{regexp.MustCompile(`^http(_[^.]*)?\.go$`), roleHTTP},
	{regexp.MustCompile(`_sqlc\.go$`), roleSQLC},
}

func roleOf(filename string) role {
	base := path.Base(filename)
	for _, r := range roleNames {
		if r.re.MatchString(base) {
			return r.role
		}
	}
	return roleOther
}

const (
	dbRel      = "internal/platform/db"
	dbJetRel   = "internal/platform/db/jet"
	apiRel     = "internal/platform/api"
	apierrRel  = "internal/platform/apierr"
	migrateRel = "internal/platform/migrate"
	purgeRel   = "internal/purge"

	jetPrefix = "github.com/go-jet/jet/"
	jetPG     = "github.com/go-jet/jet/v2/postgres"
)

// jetBanned are the identifiers of jet's postgres package that open free text or inline a value. Every function
// that ends in Column takes a free identifier, which jet quotes without escaping: it is banned too.
var jetBanned = setOf(
	"RawStatement", "Raw", "RawBool", "RawInt", "RawFloat", "RawString", "RawBytea", "RawDate", "RawTime",
	"RawTimez", "RawTimestamp", "RawTimestampz",
	"Func", "CustomExpression", "BinaryOperator", "Token", "Window",
	"NewTable", "CTE", "NewEnumValue", "Timestampz", "Timez", "Decimal",
)

// jetOutputAllowed is what the generated jet tables use of the banned list.
var jetOutputAllowed = setOf("NewTable", "NewEnumValue")

// dbCallerOnly are the identifiers of platform/db that only repo files may use.
var dbCallerOnly = setOf("Q", "Collect", "CollectOne", "Queryer")

// dbForDomain is what a service, transport or other non-repo file of a domain module may use from platform/db.
var dbForDomain = setOf(
	"WithTenant", "WithEnvironment", "WithoutTenant", "Options", "EnvironmentOptions", "Environment",
	"TenantTx", "Unscoped", "Handle", "Pool", "ErrNoRows", "ErrClosed", "ErrScopeChanged", "UniqueViolation",
	"Setting", "StatementTimeout", "NestedLoops", "JIT", "WorkMem",
)

// sqlcImports is what sqlc emits (pgx/v5 output, no overrides that import other packages).
var sqlcImports = setOf(
	"context", "time", "github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgconn", "github.com/jackc/pgx/v5/pgtype",
)

var aliasName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func setOf(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// within reports whether rel is dir or a package below it.
func within(rel, dir string) bool { return rel == dir || strings.HasPrefix(rel, dir+"/") }

func anyWithin(rel string, dirs ...string) bool {
	for _, d := range dirs {
		if within(rel, d) {
			return true
		}
	}
	return false
}

// relOf returns the path of a package inside the module ("." for the root), or "" for a package outside it.
func relOf(pkgPath string) string {
	switch {
	case pkgPath == module:
		return "."
	case strings.HasPrefix(pkgPath, module+"/"):
		return strings.TrimPrefix(pkgPath, module+"/")
	}
	return ""
}

type checker struct {
	pass *analysis.Pass
	rel  string // path of the package inside the module
	role role
	// enterprise is true for a file under ee/LICENSE: *.ee.go or a package under an ee/ directory.
	enterprise bool
	calls      map[ast.Expr]*ast.CallExpr // callee expression -> call, to tell a call from a method value
}

func run(pass *analysis.Pass) (any, error) {
	rel := relOf(pass.Pkg.Path())
	for _, f := range pass.Files {
		name := pass.Fset.PositionFor(f.Pos(), false).Filename // the real file, not a //line directive
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		c := &checker{pass: pass, rel: rel, role: roleOf(name), enterprise: isEnterprise(rel, name), calls: map[ast.Expr]*ast.CallExpr{}}
		c.checkGenerated(f)
		c.checkLicense(f, name)
		c.checkImports(f)
		c.checkBody(f)
		c.checkGenericUtility(f)
	}
	return nil, nil
}

func (c *checker) reportf(pos token.Pos, format string, args ...any) {
	c.pass.Report(analysis.Diagnostic{Pos: pos, Message: fmt.Sprintf(format, args...)})
}

// checkGenerated reports a generated-code header where sqlc or jet do not write one. golangci-lint does not
// exclude generated files from this linter, so the header exempts nothing; it is only valid in *_sqlc.go and in the
// jet output, and a *_sqlc.go file must have it. Both kinds of file go through the same checks as any other.
func (c *checker) checkGenerated(f *ast.File) {
	generated := ast.IsGenerated(f)
	switch {
	case generated && (c.role == roleSQLC || within(c.rel, dbJetRel)):
	case generated:
		c.reportf(f.Package, "a generated-code header is only allowed in sqlc output (*_sqlc.go) and the jet output")
	case c.role == roleSQLC:
		c.reportf(f.Package, "a *_sqlc.go file must be sqlc output (it has no generated-code header); name hand-written files repo*.go")
	}
}

// enterpriseSPDX is the license header of the enterprise code (ee/LICENSE).
const enterpriseSPDX = "SPDX-License-Identifier: LicenseRef-ctxflow-SUL"

// checkLicense keeps the enterprise header and the enterprise paths together. The root LICENSE puts under ee/LICENSE
// the content under any ee/ directory and the files whose name contains ".ee."; every such file must say so in its
// header, and the header is not allowed anywhere else (that code would be under the Elastic License instead).
func (c *checker) checkLicense(f *ast.File, filename string) {
	enterprisePath := c.enterprise
	header := false
	for _, g := range f.Comments {
		if g.Pos() >= f.Package {
			break
		}
		if strings.Contains(g.Text(), enterpriseSPDX) {
			header = true
		}
	}
	switch {
	case enterprisePath && !header:
		c.reportf(f.Package, "enterprise file (*.ee.go or under an ee/ directory) must start with // %s", enterpriseSPDX)
	case header && !enterprisePath:
		c.reportf(f.Package, "the enterprise header %q is only allowed in *.ee.go files or under an ee/ directory", enterpriseSPDX)
	}
}

// isEnterprise is true for a file the root LICENSE puts under ee/LICENSE: its name contains ".ee." or its package is
// under an ee/ directory.
func isEnterprise(rel, filename string) bool {
	return strings.Contains(path.Base(filename), ".ee.") || hasSegment(rel, "ee")
}

// hasSegment reports whether the slash-separated path p has seg as one of its elements.
func hasSegment(p, seg string) bool {
	for _, part := range strings.Split(p, "/") {
		if part == seg {
			return true
		}
	}
	return false
}

func (c *checker) isDomain() bool {
	return within(c.rel, "internal") && !within(c.rel, "internal/platform")
}

// inDB is platform/db itself, the data layer; the jet output below it is not.
func (c *checker) inDB() bool { return within(c.rel, dbRel) && !within(c.rel, dbJetRel) }

func (c *checker) inJetOutput() bool { return within(c.rel, dbJetRel) }

func modPath(rel string) string { return module + "/" + rel }

func (c *checker) checkImports(f *ast.File) {
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if spec.Name != nil && spec.Name.Name == "." {
			c.reportf(spec.Pos(), "import %q: dot imports hide where a name comes from; they are not allowed", p)
		}
		if msg := c.importViolation(p); msg != "" {
			c.reportf(spec.Pos(), "import %q: %s", p, msg)
		}
	}
}

func hasPathPrefix(p, prefix string) bool { return p == prefix || strings.HasPrefix(p, prefix+"/") }

func (c *checker) importViolation(p string) string {
	switch {
	case p == "C":
		return "cgo is not allowed"
	case c.role == roleSQLC:
		if !sqlcImports[p] {
			return "sqlc output imports only context, time and pgx; hand-written code does not belong in *_sqlc.go"
		}
		return ""
	case c.inJetOutput():
		if p != jetPG && p != "time" {
			return "the jet output imports only the postgres package of go-jet"
		}
		return ""
	case hasPathPrefix(p, "github.com/jackc/pgx") || p == "database/sql" || hasPathPrefix(p, "github.com/lib/pq"):
		if !anyWithin(c.rel, dbRel, migrateRel) {
			return "the Postgres drivers are only for internal/platform/db, internal/platform/migrate and sqlc output"
		}
	case p == "unsafe":
		if !within(c.rel, dbRel) {
			return "unsafe is only for internal/platform/db"
		}
	case p == "reflect":
		if !anyWithin(c.rel, dbRel, apiRel, apierrRel) {
			return "reflect is only for internal/platform/db and the contract layer (internal/platform/api, apierr)"
		}
	case hasPathPrefix(p, "github.com/danielgtaylor/huma") || hasPathPrefix(p, "github.com/go-chi/chi"):
		if !within(c.rel, apiRel) {
			return "huma and chi are only for internal/platform/api"
		}
	case strings.HasPrefix(p, jetPrefix) && p != jetPG:
		return "only the postgres package of go-jet may be imported: the other dialects have their own free-text doors"
	case p == jetPG || hasPathPrefix(p, modPath(dbJetRel)):
		if c.role != roleRepo && !within(c.rel, dbRel) {
			return "go-jet is only for repo*.go files and internal/platform/db"
		}
	}
	return c.roleImportViolation(p)
}

// roleImportViolation is the part of the import rules that depends on the role of the file.
func (c *checker) roleImportViolation(p string) string {
	switch c.role {
	case roleRules:
		switch {
		case p == modPath(dbRel):
			return "rules*.go is pure: it may not use the database"
		case hasPathPrefix(p, "os") || hasPathPrefix(p, "net") || hasPathPrefix(p, "io/fs") || p == "syscall" || p == "database/sql":
			return "rules*.go is pure: it may not do I/O"
		}
	}
	switch c.role {
	case roleRepo, roleService, roleRules:
		if p == "net/http" || hasPathPrefix(p, modPath(apiRel)) {
			return "repo*.go, service*.go and rules*.go may not use the transport"
		}
	}
	return ""
}

func (c *checker) checkBody(f *ast.File) {
	info := c.pass.TypesInfo
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if obj := info.Uses[n]; obj != nil {
				if c.enterprise {
					c.checkEnterpriseUse(n, obj)
				}
				c.checkUse(n, obj)
			}
		case *ast.FuncDecl:
			if c.enterprise {
				c.checkEnterpriseDecl(n)
			}
		case *ast.InterfaceType:
			if c.enterprise {
				c.checkEnterpriseInterface(n)
			}
		case *ast.CallExpr:
			c.calls[ast.Unparen(n.Fun)] = n
			c.checkCall(n)
		case *ast.SelectorExpr:
			c.checkSelector(n)
		case *ast.StructType:
			c.checkEmbed(n)
		}
		return true
	})
}

func pkgPath(obj types.Object) string {
	if obj == nil || obj.Pkg() == nil {
		return ""
	}
	return obj.Pkg().Path()
}

func isPackageLevel(obj types.Object) bool {
	return obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope()
}

func (c *checker) checkUse(id *ast.Ident, obj types.Object) {
	switch {
	case pkgPath(obj) == modPath(dbRel) && isPackageLevel(obj) && !within(c.rel, dbRel):
		c.checkDBUse(id, obj.Name())
	case pkgPath(obj) == jetPG:
		c.checkJetUse(id, obj)
	case c.role == roleRules:
		c.checkRulesCall(id, obj)
	}
}

func (c *checker) checkJetUse(id *ast.Ident, obj types.Object) {
	name := obj.Name()
	_, isType := obj.(*types.TypeName)
	column := !isType && strings.HasSuffix(name, "Column")
	banned := jetBanned[name] || column
	switch {
	case !banned, c.inDB():
	case c.inJetOutput() && (column || jetOutputAllowed[name]):
	case column:
		c.reportf(id.Pos(), "jet %s takes a free identifier that jet quotes without escaping: only the generated tables may build columns", name)
	default:
		c.reportf(id.Pos(), "jet %s opens free-text SQL or inlines a value: use the generated tables and bound value constructors, or add a wrapper to internal/platform/db", name)
	}
}

func (c *checker) checkDBUse(id *ast.Ident, name string) {
	switch {
	case dbCallerOnly[name]:
		if c.role != roleRepo && c.role != roleSQLC {
			c.reportf(id.Pos(), "db.%s runs SQL: only repo*.go and *_sqlc.go files may use it", name)
		}
	case name == "WithTenantSwitch":
		if !within(c.rel, purgeRel) {
			c.reportf(id.Pos(), "db.WithTenantSwitch is only for internal/purge")
		}
	case c.isDomain() && c.role != roleRepo && c.role != roleRules && c.role != roleSQLC && !dbForDomain[name]:
		c.reportf(id.Pos(), "db.%s is not available to service, transport or other non-repo files", name)
	}
}

// checkRulesCall reports a rules*.go file that uses a function declared in a repo, service or sqlc file, of this
// package or of another one.
func (c *checker) checkRulesCall(id *ast.Ident, obj types.Object) {
	fn, ok := obj.(*types.Func)
	if !ok || !fn.Pos().IsValid() {
		return
	}
	file := c.pass.Fset.PositionFor(fn.Pos(), false).Filename
	switch roleOf(file) {
	case roleRepo, roleService, roleSQLC:
		c.reportf(id.Pos(), "rules*.go is pure: it may not use %s (declared in %s)", fn.Name(), path.Base(file))
	}
}

func (c *checker) checkCall(call *ast.CallExpr) {
	id := calleeIdent(call.Fun)
	if id == nil {
		return
	}
	obj, ok := c.pass.TypesInfo.Uses[id].(*types.Func)
	if !ok {
		return
	}
	switch {
	case pkgPath(obj) == jetPG && obj.Name() == "DATE_TRUNC" && (len(call.Args) > 2 || call.Ellipsis.IsValid()):
		if !c.inDB() {
			c.reportf(id.Pos(), "jet DATE_TRUNC inlines its timezone argument: call it with two arguments")
		}
	case pkgPath(obj) == modPath(dbRel) && (obj.Name() == "Collect" || obj.Name() == "CollectOne"):
		c.checkCollectArg(call)
	}
}

func calleeIdent(fun ast.Expr) *ast.Ident {
	switch f := fun.(type) {
	case *ast.Ident:
		return f
	case *ast.SelectorExpr:
		return f.Sel
	case *ast.IndexExpr: // db.Collect[T](...)
		return calleeIdent(f.X)
	case *ast.IndexListExpr:
		return calleeIdent(f.X)
	case *ast.ParenExpr:
		return calleeIdent(f.X)
	}
	return nil
}

// checkSelector looks at every selector, not only at call targets, so a method value (f := q.Exec), a method
// expression (db.Queryer.Exec) and a method of a type parameter are seen like a call.
func (c *checker) checkSelector(sel *ast.SelectorExpr) {
	fn := c.selected(sel)
	if fn == nil {
		return
	}
	switch {
	case isSQLTextMethod(fn):
		c.checkSQLText(sel, fn)
	case pkgPath(fn) == "reflect" && reflectDynamic[fn.Name()] && !within(c.rel, dbRel):
		c.reportf(sel.Sel.Pos(), "reflect %s calls code chosen at run time: it is only for internal/platform/db", fn.Name())
	case strings.HasPrefix(pkgPath(fn), jetPrefix):
		c.checkJetStrings(sel, fn)
	}
}

func (c *checker) selected(sel *ast.SelectorExpr) *types.Func {
	if s := c.pass.TypesInfo.Selections[sel]; s != nil {
		fn, _ := s.Obj().(*types.Func)
		return fn
	}
	fn, _ := c.pass.TypesInfo.Uses[sel.Sel].(*types.Func)
	return fn
}

// isSQLTextMethod matches a function or method (Exec, Query, QueryRow) shaped like (context.Context, string, ...):
// the Queryer of platform/db, the DBTX of sqlc output and the pgx types.
func isSQLTextMethod(fn *types.Func) bool {
	switch fn.Name() {
	case "Exec", "Query", "QueryRow":
	default:
		return false
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Params().Len() < 2 {
		return false
	}
	ctx, ok := sig.Params().At(0).Type().(*types.Named)
	if !ok || ctx.Obj().Pkg() == nil || ctx.Obj().Pkg().Path() != "context" || ctx.Obj().Name() != "Context" {
		return false
	}
	text, ok := sig.Params().At(1).Type().Underlying().(*types.Basic)
	return ok && text.Kind() == types.String
}

// checkSQLText allows SQL text only in platform/db and platform/migrate, and in sqlc output in
// the shape sqlc emits: a call whose query is a package-level constant.
func (c *checker) checkSQLText(sel *ast.SelectorExpr, fn *types.Func) {
	if anyWithin(c.rel, dbRel, migrateRel) {
		return
	}
	if c.role == roleSQLC {
		if !c.isSqlcShape(sel) {
			c.reportf(sel.Sel.Pos(), "%s in sqlc output must be a call whose query is a package-level constant", fn.Name())
		}
		return
	}
	c.reportf(sel.Sel.Pos(), "%s takes SQL text: only sqlc output (*_sqlc.go) may use it, as a call; write the query in queries.sql", fn.Name())
}

func (c *checker) isSqlcShape(sel *ast.SelectorExpr) bool {
	call := c.calls[ast.Unparen(sel)]
	if call == nil || len(call.Args) < 2 {
		return false
	}
	id, ok := ast.Unparen(call.Args[1]).(*ast.Ident)
	if !ok {
		return false
	}
	k, ok := c.pass.TypesInfo.Uses[id].(*types.Const)
	return ok && isPackageLevel(k)
}

// jetBound are the jet functions whose string argument is bound as a $n parameter.
var jetBound = setOf("String", "Text", "StringArray")

// reflectDynamic are the reflect methods that call or look up code by a name chosen at run time.
var reflectDynamic = setOf("Method", "MethodByName", "Call", "CallSlice")

// checkJetStrings applies one rule to every jet function or method with a string parameter, found by its signature:
// jet writes that string into the SQL unescaped (aliases, window names, constraint names, a cast type...), so the
// argument must be a constant plain identifier. The value constructors that bind a $n parameter are the exception, and
// the functions already banned by name are reported once, by that rule. The method must be called directly: a method
// value would hide its argument.
func (c *checker) checkJetStrings(sel *ast.SelectorExpr, fn *types.Func) {
	sig, _ := fn.Type().(*types.Signature)
	if c.inDB() || c.inJetOutput() || sig == nil || !hasStringParam(sig) {
		return
	}
	recv := sig.Recv()
	if recv == nil && (jetBound[fn.Name()] || jetBanned[fn.Name()] || strings.HasSuffix(fn.Name(), "Column")) {
		return
	}
	if recv != nil && fn.Name() == "AS" && receiverName(recv.Type()) == "cast" {
		c.reportf(sel.Sel.Pos(), "CAST(...).AS inlines its type text: use the typed AS_* casts")
		return
	}
	call := c.calls[ast.Unparen(sel)]
	if call == nil {
		c.reportf(sel.Sel.Pos(), "jet %s takes a string that jet writes unescaped: call it directly so the argument can be checked", fn.Name())
		return
	}
	for i, arg := range call.Args {
		if !stringParamAt(sig, i) {
			continue
		}
		if !c.plainIdentifier(arg) || call.Ellipsis.IsValid() {
			c.reportf(arg.Pos(), "jet %s takes a constant plain identifier: jet writes the string unescaped into the SQL", fn.Name())
		}
	}
}

func (c *checker) plainIdentifier(arg ast.Expr) bool {
	v := c.pass.TypesInfo.Types[arg].Value
	return v != nil && v.Kind() == constant.String && aliasName.MatchString(constant.StringVal(v))
}

func receiverName(t types.Type) string {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	if n, ok := t.(*types.Named); ok {
		return n.Obj().Name()
	}
	return ""
}

func isStringType(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Kind() == types.String
}

// stringParamAt reports whether argument i goes to a string parameter (the elements of a variadic one included).
func stringParamAt(sig *types.Signature, i int) bool {
	n := sig.Params().Len()
	if n == 0 {
		return false
	}
	if i >= n-1 && sig.Variadic() {
		if s, ok := sig.Params().At(n - 1).Type().(*types.Slice); ok {
			return isStringType(s.Elem())
		}
	}
	return i < n && isStringType(sig.Params().At(i).Type())
}

func hasStringParam(sig *types.Signature) bool {
	for i := range sig.Params().Len() {
		if stringParamAt(sig, i) {
			return true
		}
	}
	return false
}

// checkCollectArg requires the statement of Collect to be jet's own SelectStatement: a wrapper type that
// embeds it and overrides Sql() satisfies the sealed interface but can return any text.
func (c *checker) checkCollectArg(call *ast.CallExpr) {
	if len(call.Args) == 0 {
		return
	}
	arg := call.Args[len(call.Args)-1]
	t := c.pass.TypesInfo.TypeOf(arg)
	if named, ok := t.(*types.Named); ok && pkgPath(named.Obj()) == jetPG && named.Obj().Name() == "SelectStatement" {
		return
	}
	c.reportf(arg.Pos(), "the statement of Collect must be a jet SelectStatement value, not a wrapper type")
}

// checkEmbed reports a struct that embeds a jet type: embedding a SelectStatement and overriding Sql() gets
// past the sealed interface of db.Collect.
func (c *checker) checkEmbed(st *ast.StructType) {
	if within(c.rel, dbRel) {
		return
	}
	for _, field := range st.Fields.List {
		if len(field.Names) != 0 {
			continue
		}
		t := c.pass.TypesInfo.TypeOf(field.Type)
		if p, ok := t.(*types.Pointer); ok {
			t = p.Elem()
		}
		if named, ok := t.(*types.Named); ok && strings.HasPrefix(pkgPath(named.Obj()), jetPrefix) {
			c.reportf(field.Pos(), "a struct may not embed the jet type %s: it can override Sql() and bypass the sealed statement", named.Obj().Name())
		}
	}
}

const (
	jobsRel    = "internal/platform/jobs"
	runsRel    = "internal/platform/runs"
	licenseRel = "internal/license"
	limitsRel  = "internal/limits"
)

// routeRegistrars are the identifiers of platform/api that mount a route or an operation.
var routeRegistrars = setOf("Register", "RegisterWire", "Raw")

// licenseAllowed is what enterprise code may use of the license package: the wrappers, the Gate they take, the
// Feature type and the Organization that the core hands to a sign-in. A constant of the Feature type (a feature name)
// is allowed too. Everything else is the core's business.
var licenseAllowed = setOf("FeatureRoute", "FeatureOperation", "FeatureSignIn", "Organization", "Gate", "Feature", "TenantPrincipal")

// entitlementMethods are the methods that read what an organization may use, on any receiver (an interface a module
// declares for the license service included).
var entitlementMethods = setOf("Entitlements", "HasFeature", "Limits")

// checkEnterpriseUse reports what enterprise code may not do: paid code never decides its own license. It registers
// routes only through the wrapper of the license package, registers no job directly, and uses nothing else of the
// license package nor of limits.
func (c *checker) checkEnterpriseUse(id *ast.Ident, obj types.Object) {
	pkg, name := pkgPath(obj), obj.Name()
	fn, isFunc := obj.(*types.Func)
	switch {
	case pkg == modPath(apiRel) && isFunc && routeRegistrars[name]:
		c.reportf(id.Pos(), "enterprise code registers routes only through license.FeatureRoute or license.FeatureOperation, not api.%s", name)
	case (pkg == modPath(jobsRel) || pkg == modPath(runsRel)) && isFunc && strings.HasPrefix(name, "Register"):
		c.reportf(id.Pos(), "enterprise code does not register jobs directly (%s): no wrapper exists yet that checks the license first", name)
	case pkg == modPath(licenseRel) && !licenseAllowed[name] && !isFeatureName(obj),
		pkg == modPath(limitsRel),
		isFunc && entitlementMethods[name] && fn.Signature().Recv() != nil:
		c.reportf(id.Pos(), "enterprise code does not read entitlements (%s): the license check lives in the core, around the enterprise code", name)
	}
}

// isFeatureName is true for a constant of the license.Feature type: the name of a paid feature.
func isFeatureName(obj types.Object) bool {
	if _, ok := obj.(*types.Const); !ok {
		return false
	}
	named, ok := obj.Type().(*types.Named)
	return ok && pkgPath(named.Obj()) == modPath(licenseRel) && named.Obj().Name() == "Feature"
}

// checkEnterpriseDecl reports the declaration of a method that reads entitlements (a forged reader): the use rule
// sees what a file calls, not what it defines.
func (c *checker) checkEnterpriseDecl(d *ast.FuncDecl) {
	if d.Recv != nil && entitlementMethods[d.Name.Name] {
		c.reportf(d.Name.Pos(), "enterprise code does not read entitlements (%s): the license check lives in the core, around the enterprise code", d.Name.Name)
	}
}

// checkEnterpriseInterface reports a method that reads entitlements in an interface type (the same forged reader).
func (c *checker) checkEnterpriseInterface(t *ast.InterfaceType) {
	for _, m := range t.Methods.List {
		for _, name := range m.Names {
			if entitlementMethods[name.Name] {
				c.reportf(name.Pos(), "enterprise code does not read entitlements (%s): the license check lives in the core, around the enterprise code", name.Name)
			}
		}
	}
}
