// Command sharedgen writes the TypeScript files of shared/generated from the Go source of truth, so the web app and the tests
// carry no hand-written copy of it: the permission matrix of the organization roles (internal/auth) and the error-code catalogue
// (internal/platform/apierr). Everything else the web app knows about the wire comes from the OpenAPI document (pnpm api:generate).
//
// Usage, from go/:
//
//	go run ./tools/sharedgen          write the files
//	go run ./tools/sharedgen -check   regenerate in memory and compare with the files (exit 1 on a difference)
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

const (
	defaultDir = "../shared/generated"
	header     = "// Generated from the Go core by `make shared-gen` (go/tools/sharedgen): do not edit.\n"
	lineWidth  = 80
)

func main() {
	dir := flag.String("dir", defaultDir, "directory of the generated files")
	check := flag.Bool("check", false, "compare the regenerated files with the tree instead of writing them")
	flag.Parse()
	if err := run(*dir, *check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir string, check bool) error {
	access, err := accessTS()
	if err != nil {
		return err
	}
	files := map[string][]byte{
		"access.ts":      access,
		"error-codes.ts": errorCodesTS(),
	}
	if !check {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create directory: %w", err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("open %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	if check {
		return checkFiles(root, dir, names, files)
	}
	for _, name := range names {
		if err := root.WriteFile(name, files[name], 0o600); err != nil {
			return fmt.Errorf("write %s: %w", filepath.Join(dir, name), err)
		}
	}
	return nil
}

// checkFiles fails when a file of root is missing or differs from what the generator makes of it.
func checkFiles(root *os.Root, dir string, names []string, files map[string][]byte) error {
	var stale []string
	for _, name := range names {
		if have, err := root.ReadFile(name); err != nil || !bytes.Equal(have, files[name]) {
			stale = append(stale, filepath.Join(dir, name))
		}
	}
	if len(stale) > 0 {
		return fmt.Errorf("stale generated files (run make shared-gen):\n  %s", strings.Join(stale, "\n  "))
	}
	return nil
}

// tsStrings is a TypeScript array of strings, on one line when it fits after the given prefix and indentation (as prettier prints it).
func tsStrings(items []string, indent int, prefix string, suffix string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = strconv.Quote(item)
	}
	one := "[" + strings.Join(quoted, ", ") + "]"
	if indent+len(prefix)+len(one)+len(suffix) <= lineWidth {
		return one
	}
	pad := strings.Repeat(" ", indent+2)
	return "[\n" + pad + strings.Join(quoted, ",\n"+pad) + ",\n" + strings.Repeat(" ", indent) + "]"
}

// resourceActions is every action any role holds on each resource, in order of first appearance from the most privileged role,
// and the resource names sorted.
func resourceActions(matrix map[auth.Role]map[string][]string) (map[string][]string, []string) {
	union := map[string][]string{}
	for _, r := range auth.Roles() {
		for resource, actions := range matrix[r] {
			for _, a := range actions {
				if !slices.Contains(union[resource], a) {
					union[resource] = append(union[resource], a)
				}
			}
			if _, ok := union[resource]; !ok {
				union[resource] = []string{}
			}
		}
	}
	resources := make([]string, 0, len(union))
	for resource := range union {
		resources = append(resources, resource)
	}
	slices.Sort(resources)
	return union, resources
}

// accessTS is the permission matrix: the roles in descending privilege order and what each role allows. The first role (the owner)
// must hold every action of every resource: the web app builds its access control statement from it.
func accessTS() ([]byte, error) {
	matrix := auth.Matrix()
	union, resources := resourceActions(matrix)
	owner := auth.Roles()[0]
	for _, resource := range resources {
		if !slices.Equal(matrix[owner][resource], union[resource]) {
			return nil, fmt.Errorf("the %s role must hold every action of %s: %v, not %v", owner, resource, union[resource], matrix[owner][resource])
		}
	}
	roles := make([]string, 0, len(auth.Roles()))
	for _, r := range auth.Roles() {
		roles = append(roles, string(r))
	}
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("\n/** Roles in descending privilege order. */\n")
	b.WriteString("export const ORG_ROLES = " + tsStrings(roles, 0, "export const ORG_ROLES = ", " as const;") + " as const;\n")
	writeRoleStatements(&b, matrix, resources)
	return []byte(b.String()), nil
}

// writeRoleStatements writes what each role allows. The owner is written as the admin plus what differs, so that the two
// long and almost equal lists are not repeated.
func writeRoleStatements(b *strings.Builder, matrix map[auth.Role]map[string][]string, resources []string) {
	entry := func(r auth.Role, resource string) string {
		return "    " + resource + ": " + tsStrings(matrix[r][resource], 4, resource+": ", ",") + ",\n"
	}
	owner, admin := auth.Roles()[0], auth.Roles()[1]
	const base = "ADMIN_STATEMENTS"
	b.WriteString("\nconst " + base + " = {\n")
	for _, resource := range resources {
		// One level less of indentation than inside ROLE_STATEMENTS.
		b.WriteString("  " + resource + ": " + tsStrings(matrix[admin][resource], 2, resource+": ", ",") + ",\n")
	}
	b.WriteString("} as const;\n")
	b.WriteString("\n/** What each role allows: the actions per resource. */\nexport const ROLE_STATEMENTS = {\n")
	for _, r := range auth.Roles() {
		switch r {
		case admin:
			b.WriteString("  " + string(r) + ": " + base + ",\n")
			continue
		case owner:
			b.WriteString("  " + string(r) + ": {\n    ..." + base + ",\n")
			for _, resource := range resources {
				if !slices.Equal(matrix[r][resource], matrix[admin][resource]) {
					b.WriteString(entry(r, resource))
				}
			}
		default:
			b.WriteString("  " + string(r) + ": {\n")
			for _, resource := range resources {
				b.WriteString(entry(r, resource))
			}
		}
		b.WriteString("  },\n")
	}
	b.WriteString("} as const;\n")
}

// errorCodesTS is the typed `data` payload of each error code that carries one.
func errorCodesTS() []byte {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString(errorDataTS())
	return []byte(b.String())
}

// errorDataTS declares the data payload of each error code that carries one: one interface per payload type, then the
// map from code to payload.
func errorDataTS() string {
	var b strings.Builder
	declared := map[string]bool{}
	var codes []string
	for _, e := range apierr.Entries() {
		sh := apierr.DataShape(e.Code)
		if sh == nil {
			continue
		}
		if !declared[sh.Name] {
			declared[sh.Name] = true
			fmt.Fprintf(&b, "\ninterface %s %s\n", sh.Name, tsType(*sh, "", 0))
		}
		codes = append(codes, fmt.Sprintf("  %s: %s;\n", e.Code, sh.Name))
	}
	b.WriteString("\n/** The `data` of each error code that carries one. */\nexport interface ErrorData {\n")
	b.WriteString(strings.Join(codes, ""))
	b.WriteString("}\n")
	return b.String()
}

// tsType renders the wire shape of an error payload as a TypeScript type: an enum as a union of literals, a nullable value
// as `| null`. indent is the indentation of the line the type starts on, lead the width of what precedes the type on it.
func tsType(sh apierr.Shape, indent string, lead int) string {
	typ := "string | number"
	switch sh.Kind {
	case apierr.KindString:
		typ = tsString(sh.Enum, indent, lead)
	case apierr.KindNumber:
		typ = "number"
	case apierr.KindBoolean:
		typ = "boolean"
	case apierr.KindArray:
		typ = "Array<" + tsType(*sh.Elem, indent, lead+len("Array<")) + ">"
	case apierr.KindObject:
		typ = tsObject(sh.Fields, indent)
	case apierr.KindAny:
	}
	if sh.Nullable {
		typ += " | null"
	}
	return typ
}

// tsString renders a string, or a union of literals when it has an enum (broken over lines the way prettier does when long).
func tsString(enum []string, indent string, lead int) string {
	if len(enum) == 0 {
		return "string"
	}
	literals := make([]string, len(enum))
	for i, l := range enum {
		literals[i] = strconv.Quote(l)
	}
	typ := strings.Join(literals, " | ")
	if len(indent)+lead+len(typ)+1 <= lineWidth {
		return typ
	}
	return "\n" + indent + "  | " + strings.Join(literals, "\n"+indent+"  | ")
}

// tsObject renders the fields of an object type, one per line.
func tsObject(fields []apierr.Field, indent string) string {
	var b strings.Builder
	b.WriteString("{\n")
	for _, f := range fields {
		ft := tsType(f.Shape, indent+"  ", len(f.Name)+2)
		sep := " "
		if strings.HasPrefix(ft, "\n") {
			sep = ""
		}
		fmt.Fprintf(&b, "%s  %s:%s%s;\n", indent, f.Name, sep, ft)
	}
	b.WriteString(indent + "}")
	return b.String()
}
