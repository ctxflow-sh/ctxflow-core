package harness

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
)

// spec is go/openapi.json, the document the Go binary produces (`ctxflow openapi`), loaded once.
var spec struct {
	once   sync.Once
	doc    *openapi3.T
	router routers.Router
	err    error
}

func loadSpec() (*openapi3.T, routers.Router, error) {
	spec.once.Do(func() {
		doc, err := openapi3.NewLoader().LoadFromFile(filepath.Join(goDir, "openapi.json"))
		if err != nil {
			spec.err = err
			return
		}
		spec.doc = doc
		spec.router, spec.err = gorillamux.NewRouter(doc)
	})
	return spec.doc, spec.router, spec.err
}

// ValidateContract checks the body of r against the response schema that go/openapi.json declares for the request
// that produced it (found by method and path). Only declared statuses are checked: a status the operation does not
// declare passes, so assert the status first (callers do) and then validate. The test fails when no operation
// matches the request.
func (r Resp) ValidateContract(t testing.TB) {
	t.Helper()
	_, router, err := loadSpec()
	if err != nil {
		t.Fatalf("load go/openapi.json: %v", err)
	}
	u, err := url.Parse(r.target)
	if err != nil {
		t.Fatalf("contract: %v", err)
	}
	req, err := http.NewRequestWithContext(context.Background(), r.method, "http://localhost"+u.RequestURI(), nil)
	if err != nil {
		t.Fatalf("contract: %v", err)
	}
	route, params, err := router.FindRoute(req)
	if err != nil {
		t.Fatalf("contract: no operation for %s %s: %v", r.method, u.Path, err)
	}
	err = openapi3filter.ValidateResponse(context.Background(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route},
		Status:                 r.Status,
		Header:                 r.Header,
		Body:                   nopCloser{bytes.NewReader(r.Body)},
		Options:                &openapi3filter.Options{IncludeResponseStatus: false},
	})
	if err != nil {
		t.Fatalf("contract: %s %s -> %d does not match go/openapi.json: %v\n%s", r.method, u.Path, r.Status, err, r.Body)
	}
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }

// SpecOperation is one operation of go/openapi.json.
type SpecOperation struct {
	// Key is "METHOD path", the path under /api/v1.
	Key         string
	OperationID string
	Method      string
	Path        string
	// Status is the x-status of the operation: "planned" or "done".
	Status string
	// Audience is the x-audience: "public" or "internal".
	Audience string
	// MCPExpose is x-mcp-expose.
	MCPExpose bool
}

// SpecOperations lists every operation of go/openapi.json, sorted by key.
func SpecOperations(t testing.TB) []SpecOperation {
	t.Helper()
	doc, _, err := loadSpec()
	if err != nil {
		t.Fatalf("load go/openapi.json: %v", err)
	}
	var ops []SpecOperation
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			status, _ := op.Extensions["x-status"].(string)
			audience, _ := op.Extensions["x-audience"].(string)
			expose, _ := op.Extensions["x-mcp-expose"].(bool)
			if status == "" || audience == "" {
				t.Fatalf("%s %s: operation without x-status or x-audience", method, path)
			}
			ops = append(ops, SpecOperation{
				Key: fmt.Sprintf("%s %s", strings.ToUpper(method), path), OperationID: op.OperationID,
				Method: strings.ToUpper(method), Path: path, Status: status, Audience: audience, MCPExpose: expose,
			})
		}
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].Key < ops[j].Key })
	return ops
}

// readFile reads a file of the checkout relative to the repository root.
func readFile(t testing.TB, rel string) []byte {
	t.Helper()
	root, err := os.OpenRoot(repoRoot)
	if err != nil {
		t.Fatalf("open %s: %v", repoRoot, err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(rel)
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return data
}
