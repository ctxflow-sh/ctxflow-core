package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/golangci/dupl/job"
	"github.com/golangci/dupl/syntax"
)

// duplThreshold is the size of a clone in tokens: the same value as the `-t` flag of dupl. The `dupl` linter of
// golangci-lint runs at its own, higher threshold and stops the build on large clones; this metric counts the small
// ones too and is never allowed to rise.
const duplThreshold = 50

// integrationDir is the directory of the integration test module (its own go.mod). The core metric leaves it out; its
// own metric counts every Go file in it, tests and the license stub included, so that test helpers are not copy-pasted.
const integrationDir = "integration"

// duplScope says which files a dupl metric counts.
type duplScope struct {
	// inModule is true for the metric of the integration module: only files under integrationDir, _test.go included.
	inModule bool
}

// accepts reports whether a Go file counts for the metric. Core: the hand-written, non-test code outside the
// integration module; the sqlc and jet output is generated, testdata is not part of the program, and the tests are
// left out like the generated code is left out of the TypeScript ratchet. Integration module: every Go file in it.
func (sc duplScope) accepts(name string) bool {
	inIntegration := strings.HasPrefix(name, integrationDir+"/")
	switch {
	case !strings.HasSuffix(name, ".go"), strings.HasSuffix(name, "_sqlc.go"):
		return false
	case sc.inModule != inIntegration:
		return false
	case !sc.inModule && strings.HasSuffix(name, "_test.go"):
		return false
	case strings.HasPrefix(name, "internal/platform/db/jet/"):
		return false
	}
	for _, part := range strings.Split(path.Dir(name), "/") {
		if part == "testdata" || part == "bin" || (part != "." && strings.HasPrefix(part, ".")) {
			return false
		}
	}
	return true
}

// countClones returns the number of clone groups that dupl finds at duplThreshold in the Go files of fsys that the scope
// counts. A group is a set of two or more places with the same token sequence, however many places it has (the same
// grouping that dupl prints: one entry per group). dir is the directory of fsys on disk, which dupl reads by path.
func countClones(fsys fs.FS, dir string, scope duplScope) (int, error) {
	files, err := duplFiles(fsys, dir, scope)
	if err != nil {
		return 0, err
	}
	if scope.inModule {
		var cleanup func()
		if files, cleanup, err = unqualified(files, dir); err != nil {
			return 0, err
		}
		defer cleanup()
	}
	feed := make(chan string)
	go func() {
		defer close(feed)
		for _, f := range files {
			feed <- f
		}
	}()
	tree, data, done := job.BuildTree(job.Parse(feed))
	<-done
	tree.Update(&syntax.Node{Type: -1}) // ends the stream

	groups := map[string]map[string]bool{} // hash of the clone -> the places (file:position) it occurs at
	for m := range tree.FindDuplOver(duplThreshold) {
		match := syntax.FindSyntaxUnits(*data, m, duplThreshold)
		if groups[match.Hash] == nil && len(match.Frags) > 0 {
			groups[match.Hash] = map[string]bool{}
		}
		for _, frag := range match.Frags {
			groups[match.Hash][fmt.Sprintf("%s:%d", frag[0].Filename, frag[0].Pos)] = true
		}
	}
	count := 0
	for _, places := range groups {
		if len(places) > 1 {
			count++
		}
	}
	return count, nil
}

// harnessQualifier is how a test package names the shared helpers: harness.StartServer.
var harnessQualifier = regexp.MustCompile(`\bharness\.`)

// unqualified copies the files of the integration module into a temporary directory with the `harness.` qualifier taken
// out and the suite wiring blanked (see blankWiring), and returns the copies. A helper pasted from the harness into a test package then has the same tokens as the
// original: with the qualifier the selector expressions differ, and the clone falls under the threshold. The names of the
// copies keep the path of the original, so the groups still point at it. cleanup removes the directory.
func unqualified(files []string, root string) (copies []string, cleanup func(), err error) {
	tmp, err := os.MkdirTemp("", "quality-dupl-")
	if err != nil {
		return nil, nil, err
	}
	cleanup = func() { _ = os.RemoveAll(tmp) }
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		rel, err := filepath.Rel(root, f)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		out := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
			cleanup()
			return nil, nil, err
		}
		if err := os.WriteFile(out, blankWiring(harnessQualifier.ReplaceAll(src, nil)), 0o600); err != nil {
			cleanup()
			return nil, nil, err
		}
		copies = append(copies, out)
	}
	return copies, cleanup, nil
}

// blankWiring replaces with spaces the statements that only wire a suite: `t.Run(name, f)` where f is an identifier or a
// method value (s.method, x.y.z), or a func literal that holds only such statements. A suite lists its cases like this in every package, so the lists would be clones of
// each other without being code to share. A t.Run with a func literal is wiring only when its body holds nothing but wiring (a group
// of cases); with any other statement it is a test body and stays, like every other statement. Line breaks are kept. A file that does not parse is returned as it is.
func blankWiring(src []byte) []byte {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return src
	}
	out := append([]byte(nil), src...)
	ast.Inspect(file, func(n ast.Node) bool {
		stmt, ok := n.(*ast.ExprStmt)
		if !ok || !isWiring(stmt.X) {
			return true
		}
		for i := fset.Position(stmt.Pos()).Offset; i < fset.Position(stmt.End()).Offset; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
		return false
	})
	return out
}

// isWiring reports whether expr is a call `<ident>.Run(<any>, f)` where f is an identifier or a selector chain of
// identifiers (a function or a method value), or a func literal whose body holds only wiring statements: a group of cases.
func isWiring(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 2 {
		return false
	}
	fn, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || fn.Sel.Name != "Run" {
		return false
	}
	if _, ok := fn.X.(*ast.Ident); !ok {
		return false
	}
	if lit, ok := call.Args[1].(*ast.FuncLit); ok {
		return onlyWiring(lit.Body)
	}
	return isNameChain(call.Args[1])
}

// onlyWiring reports whether every statement of body is wiring. An empty body is not wiring.
func onlyWiring(body *ast.BlockStmt) bool {
	for _, st := range body.List {
		if es, ok := st.(*ast.ExprStmt); !ok || !isWiring(es.X) {
			return false
		}
	}
	return len(body.List) > 0
}

// isNameChain reports whether expr is an identifier or a selector chain of identifiers (a function or a method value).
func isNameChain(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return isNameChain(e.X)
	}
	return false
}

// duplFiles lists the files that count for the metric, as paths on disk.
func duplFiles(fsys fs.FS, dir string, scope duplScope) ([]string, error) {
	var files []string
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && scope.accepts(name) {
			files = append(files, filepath.Join(dir, filepath.FromSlash(name)))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list Go files: %w", err)
	}
	sort.Strings(files)
	return files, nil
}
