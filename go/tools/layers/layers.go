// Package layers is the analyzer that enforces the layers and the SQL rules of the Go core. The rules are
// listed in go/ARCHITECTURE.md ("Enforced rules"); golangci-lint runs it as a module plugin (see
// .custom-gcl.yml in go/).
//
// The role of a file is its name: repo*.go, service*.go, rules*.go, http*.go and the sqlc output *_sqlc.go.
// Test files are not analyzed.
package layers

import (
	"fmt"
	"go/ast"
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
	migrateRel = "internal/platform/migrate"
	purgeRel   = "internal/purge"
	baselineEx = "cmd/baseline"

	jetPrefix = "github.com/go-jet/jet/"
	jetPG     = "github.com/go-jet/jet/v2/postgres"
)

// jetBanned are the identifiers of jet's postgres package that open free text or inline an argument.
var jetBanned = setOf(
	"RawStatement", "Raw", "RawBool", "RawInt", "RawFloat", "RawString", "RawBytea", "RawDate", "RawTime",
	"RawTimez", "RawTimestamp", "RawTimestampz",
	"Func", "CustomExpression", "BinaryOperator", "Token", "Window",
	"NewTable", "CTE", "NewEnumValue", "Timestampz", "Timez", "Decimal",
)

// dbCallerOnly are the identifiers of platform/db that only repo files may use.
var dbCallerOnly = setOf("Q", "Collect", "CollectOne", "Queryer")

// dbForDomain is what a service, transport or other non-repo file of a domain module may use from platform/db.
var dbForDomain = setOf(
	"WithTenant", "WithEnvironment", "WithoutTenant", "Options", "EnvironmentOptions", "Environment",
	"TenantTx", "Unscoped", "Handle", "Pool", "ErrNoRows", "ErrClosed", "ErrScopeChanged", "UniqueViolation",
	"Setting", "StatementTimeout", "NestedLoops", "JIT", "WorkMem",
)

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

// split returns the module prefix of a package path of the core and the path relative to the module (the part
// from internal/ or cmd/). Other paths give an empty relative path.
func split(pkgPath string) (prefix, rel string) {
	for _, marker := range []string{"/internal/", "/cmd/"} {
		if i := strings.Index(pkgPath, marker); i >= 0 {
			return pkgPath[:i], pkgPath[i+1:]
		}
	}
	return "", ""
}

type checker struct {
	pass   *analysis.Pass
	prefix string // module prefix, "" when the package is not under internal/ or cmd/
	rel    string // path of the package inside the module
	role   role
}

func run(pass *analysis.Pass) (any, error) {
	prefix, rel := split(pass.Pkg.Path())
	for _, f := range pass.Files {
		name := pass.Fset.PositionFor(f.Pos(), false).Filename // the real file, not a //line directive
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		c := &checker{pass: pass, prefix: prefix, rel: rel, role: roleOf(name)}
		if c.checkGenerated(f) {
			continue
		}
		c.checkImports(f)
		c.checkBody(f)
	}
	return nil, nil
}

func (c *checker) reportf(pos token.Pos, format string, args ...any) {
	c.pass.Report(analysis.Diagnostic{Pos: pos, Message: fmt.Sprintf(format, args...)})
}

// checkGenerated returns true for generated files. golangci-lint does not exclude generated files from this
// linter, so a hand-written file with a "Code generated" header gets no exemption: only sqlc output (*_sqlc.go)
// and the jet output may carry it, and *_sqlc.go must carry it.
func (c *checker) checkGenerated(f *ast.File) bool {
	generated := ast.IsGenerated(f)
	switch {
	case generated && (c.role == roleSQLC || within(c.rel, dbJetRel)):
		return true
	case generated:
		c.reportf(f.Package, "a generated-code header is only allowed in sqlc output (*_sqlc.go) and the jet output; it exempts the file from the linters")
		return true
	case c.role == roleSQLC:
		c.reportf(f.Package, "a *_sqlc.go file must be sqlc output (it has no generated-code header); name hand-written files repo*.go")
	}
	return false
}

func (c *checker) isDomain() bool {
	return within(c.rel, "internal") && !within(c.rel, "internal/platform")
}

func (c *checker) inModule(rel string) string { return c.prefix + "/" + rel }

func (c *checker) checkImports(f *ast.File) {
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if msg := c.importViolation(p); msg != "" {
			c.reportf(spec.Pos(), "import %q: %s", p, msg)
		}
	}
}

func hasPathPrefix(p, prefix string) bool { return p == prefix || strings.HasPrefix(p, prefix+"/") }

func (c *checker) importViolation(p string) string {
	switch {
	case hasPathPrefix(p, "github.com/jackc/pgx") || p == "database/sql" || hasPathPrefix(p, "github.com/lib/pq"):
		if !anyWithin(c.rel, dbRel, migrateRel, baselineEx) {
			return "the Postgres drivers are only for internal/platform/db, internal/platform/migrate, cmd/baseline and sqlc output"
		}
	case p == "unsafe" || p == "reflect":
		if !within(c.rel, dbRel) {
			return p + " is only for internal/platform/db"
		}
	case hasPathPrefix(p, "github.com/danielgtaylor/huma") || hasPathPrefix(p, "github.com/go-chi/chi"):
		if !within(c.rel, apiRel) {
			return "huma and chi are only for internal/platform/api"
		}
	case strings.HasPrefix(p, jetPrefix) || (c.prefix != "" && hasPathPrefix(p, c.inModule(dbJetRel))):
		if c.role != roleRepo && !within(c.rel, dbRel) {
			return "go-jet is only for repo*.go files and internal/platform/db"
		}
	case c.prefix != "" && p == c.inModule(dbRel) && c.role == roleRules:
		return "rules*.go is pure: it may not use the database"
	case p == "net/http" || (c.prefix != "" && hasPathPrefix(p, c.inModule(apiRel))):
		switch c.role {
		case roleRepo, roleService, roleRules:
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
				c.checkUse(n, obj)
			}
		case *ast.CallExpr:
			c.checkCall(n)
		case *ast.StructType:
			c.checkEmbed(n)
		}
		return true
	})
}

func pkgPath(obj types.Object) string {
	if obj.Pkg() == nil {
		return ""
	}
	return obj.Pkg().Path()
}

func isPackageLevel(obj types.Object) bool {
	return obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope()
}

func (c *checker) checkUse(id *ast.Ident, obj types.Object) {
	switch {
	case c.prefix != "" && pkgPath(obj) == c.inModule(dbRel) && isPackageLevel(obj) && !within(c.rel, dbRel):
		c.checkDBUse(id, obj.Name())
	case pkgPath(obj) == jetPG && jetBanned[obj.Name()] && !within(c.rel, dbRel):
		c.reportf(id.Pos(), "jet %s opens free-text SQL or inlines a value: use the generated tables and bound value constructors, or add a wrapper to internal/platform/db", obj.Name())
	case c.role == roleRules:
		c.checkRulesCall(id, obj)
	}
}

func (c *checker) checkDBUse(id *ast.Ident, name string) {
	switch {
	case dbCallerOnly[name]:
		if c.role != roleRepo {
			c.reportf(id.Pos(), "db.%s runs SQL: only repo*.go and *_sqlc.go files may use it", name)
		}
	case name == "WithTenantSwitch":
		if !within(c.rel, purgeRel) {
			c.reportf(id.Pos(), "db.WithTenantSwitch is only for internal/purge")
		}
	case c.isDomain() && c.role != roleRepo && c.role != roleRules && !dbForDomain[name]:
		c.reportf(id.Pos(), "db.%s is not available to service, transport or other non-repo files", name)
	}
}

// checkRulesCall reports a rules*.go file that calls code declared in a repo, service or sqlc file.
func (c *checker) checkRulesCall(id *ast.Ident, obj types.Object) {
	fn, ok := obj.(*types.Func)
	if !ok || !fn.Pos().IsValid() {
		return
	}
	file := c.pass.Fset.PositionFor(fn.Pos(), false).Filename
	switch roleOf(file) {
	case roleRepo, roleService, roleSQLC:
		c.reportf(id.Pos(), "rules*.go is pure: it may not call %s (declared in %s)", fn.Name(), path.Base(file))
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
	case c.isSQLTextMethod(obj):
		if !anyWithin(c.rel, dbRel, migrateRel, baselineEx) {
			c.reportf(id.Pos(), "%s takes SQL text: only sqlc output (*_sqlc.go) may call it; write the query in queries.sql", obj.Name())
		}
	case pkgPath(obj) == jetPG && obj.Name() == "DATE_TRUNC" && (len(call.Args) > 2 || call.Ellipsis.IsValid()):
		if !within(c.rel, dbRel) {
			c.reportf(id.Pos(), "jet DATE_TRUNC inlines its timezone argument: call it with two arguments")
		}
	case c.prefix != "" && pkgPath(obj) == c.inModule(dbRel) && (obj.Name() == "Collect" || obj.Name() == "CollectOne"):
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

// isSQLTextMethod matches a method (Exec, Query, QueryRow) shaped like (context.Context, string, ...): the
// Queryer of platform/db, the DBTX of sqlc output and the pgx types.
func (c *checker) isSQLTextMethod(fn *types.Func) bool {
	switch fn.Name() {
	case "Exec", "Query", "QueryRow":
	default:
		return false
	}
	sig, ok := fn.Type().(*types.Signature)
	if !ok || sig.Recv() == nil || sig.Params().Len() < 2 {
		return false
	}
	ctx, ok := sig.Params().At(0).Type().(*types.Named)
	if !ok || ctx.Obj().Pkg() == nil || ctx.Obj().Pkg().Path() != "context" || ctx.Obj().Name() != "Context" {
		return false
	}
	text, ok := sig.Params().At(1).Type().Underlying().(*types.Basic)
	return ok && text.Kind() == types.String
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
