package layers

import (
	"go/ast"
	"go/types"
	"strings"
)

// checkGenericUtility reports a top-level generic function outside internal/platform that does not know the
// domain: its parameters, results and type-parameter constraints mention only type parameters, predeclared types and
// standard-library types. Such a function is a general utility and belongs in internal/platform. Methods, functions
// without type parameters and generic functions that use a type of this module (or of another third-party package)
// are not reported.
func (c *checker) checkGenericUtility(f *ast.File) {
	if c.rel == "" || within(c.rel, "internal/platform") {
		return
	}
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Recv != nil || fd.Type.TypeParams == nil || len(fd.Type.TypeParams.List) == 0 {
			continue
		}
		fn, ok := c.pass.TypesInfo.Defs[fd.Name].(*types.Func)
		if !ok {
			continue
		}
		sig, ok := fn.Type().(*types.Signature)
		if !ok || !onlyGeneralTypes(sig) {
			continue
		}
		c.reportf(fd.Name.Pos(), "%s is a general utility (generic, and it mentions no type of this module): move it to internal/platform", fd.Name.Name)
	}
}

// onlyGeneralTypes reports whether the signature, and the constraints of its type parameters, mention only type
// parameters, predeclared types and standard-library types.
func onlyGeneralTypes(sig *types.Signature) bool {
	for tp := range sig.TypeParams().TypeParams() {
		if !generalType(tp.Constraint()) {
			return false
		}
	}
	return generalType(sig.Params()) && generalType(sig.Results())
}

// isStdlib reports whether an import path belongs to the standard library: it is not in this module and its first
// element has no dot.
func isStdlib(p string) bool {
	first, _, _ := strings.Cut(p, "/")
	return relOf(p) == "" && !strings.Contains(first, ".")
}

// generalType reports whether t mentions only type parameters, predeclared types and standard-library types.
func generalType(t types.Type) bool {
	switch t := t.(type) {
	case *types.Basic, *types.TypeParam:
		return true
	case *types.Named:
		if p := t.Obj().Pkg(); p != nil && !isStdlib(p.Path()) {
			return false
		}
		for arg := range t.TypeArgs().Types() {
			if !generalType(arg) {
				return false
			}
		}
		return true
	case *types.Alias:
		return generalType(types.Unalias(t))
	case *types.Pointer:
		return generalType(t.Elem())
	case *types.Slice:
		return generalType(t.Elem())
	case *types.Array:
		return generalType(t.Elem())
	case *types.Chan:
		return generalType(t.Elem())
	case *types.Map:
		return generalType(t.Key()) && generalType(t.Elem())
	case *types.Tuple:
		for v := range t.Variables() {
			if !generalType(v.Type()) {
				return false
			}
		}
		return true
	case *types.Signature:
		return generalType(t.Params()) && generalType(t.Results())
	case *types.Struct:
		for i := range t.NumFields() {
			if !generalType(t.Field(i).Type()) {
				return false
			}
		}
		return true
	case *types.Interface:
		return generalInterface(t)
	case *types.Union:
		for i := range t.Len() {
			if !generalType(t.Term(i).Type()) {
				return false
			}
		}
		return true
	}
	return false
}

func generalInterface(t *types.Interface) bool {
	for i := range t.NumExplicitMethods() {
		if !generalType(t.ExplicitMethod(i).Type()) {
			return false
		}
	}
	for i := range t.NumEmbeddeds() {
		if !generalType(t.EmbeddedType(i)) {
			return false
		}
	}
	return true
}
