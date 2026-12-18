package main

import (
	"fmt"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The guards keep the `layers` analyzer switched on and able to see every file. They read the configuration of the
// linter and the Go sources; a change to one of these files needs the owner's approval.

const (
	golangciFile  = ".golangci.yml"
	customGclFile = ".custom-gcl.yml"
	// generatedPaths is the one exclusion allowed: the generated output (sqlc, jet) for the linters that would
	// lint it. `layers` is never excluded.
	generatedPaths = `(_sqlc\.go|internal/platform/db/jet/.*)$`
	pluginModule   = "github.com/ctxflow-sh/ctxflow-core/go/tools/layers"
)

// guardProblems returns the violations of the guards.
func guardProblems(fsys fs.FS) []string {
	var problems []string
	problems = append(problems, checkGolangci(fsys)...)
	problems = append(problems, checkCustomGcl(fsys)...)
	problems = append(problems, checkMakefile(fsys)...)
	allowed, err := sqlcFiles(fsys)
	if err != nil {
		problems = append(problems, err.Error())
	}
	problems = append(problems, checkSources(fsys, allowed)...)
	return problems
}

func readYAML(fsys fs.FS, name string) (map[string]any, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	var m map[string]any
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return m, nil
}

// onlyKeys reports the keys of m that are not in allowed.
func onlyKeys(where string, m map[string]any, allowed ...string) []string {
	var out []string
	for k := range m {
		if !slices.Contains(allowed, k) {
			out = append(out, fmt.Sprintf("%s: unexpected key %q (the analyzer could be silenced with it)", where, k))
		}
	}
	slices.Sort(out)
	return out
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asStrings(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, e := range list {
		s, _ := e.(string)
		out = append(out, s)
	}
	return out
}

// checkGolangci fails unless `layers` is enabled and nothing excludes it or hides issues.
func checkGolangci(fsys fs.FS) []string {
	cfg, err := readYAML(fsys, golangciFile)
	if err != nil {
		return []string{err.Error()}
	}
	p := onlyKeys(golangciFile, cfg, "version", "run", "issues", "linters", "formatters")
	p = append(p, onlyKeys(golangciFile+" run", asMap(cfg["run"]), "timeout", "build-tags")...)
	issues := asMap(cfg["issues"])
	p = append(p, onlyKeys(golangciFile+" issues", issues, "uniq-by-line", "max-issues-per-linter", "max-same-issues")...)
	if v, ok := issues["uniq-by-line"]; ok && v != false {
		p = append(p, golangciFile+": issues.uniq-by-line must be false")
	}
	for _, key := range []string{"max-issues-per-linter", "max-same-issues"} {
		if v, ok := issues[key]; ok && v != 0 {
			p = append(p, golangciFile+": issues."+key+" must be 0 (no limit)")
		}
	}
	linters := asMap(cfg["linters"])
	p = append(p, onlyKeys(golangciFile+" linters", linters, "default", "enable", "exclusions", "settings")...)
	if linters["default"] != "none" {
		p = append(p, golangciFile+": linters.default must be none")
	}
	if !slices.Contains(asStrings(linters["enable"]), "layers") {
		p = append(p, golangciFile+`: the "layers" linter must be enabled`)
	}
	settings := asMap(linters["settings"])
	custom := asMap(asMap(settings["custom"])["layers"])
	if custom["type"] != "module" {
		p = append(p, golangciFile+": linters.settings.custom.layers must have type: module")
	}
	p = append(p, onlyKeys(golangciFile+" custom.layers", custom, "type", "description")...)
	return append(p, checkExclusions(asMap(linters["exclusions"]))...)
}

func checkExclusions(ex map[string]any) []string {
	p := onlyKeys(golangciFile+" exclusions", ex, "generated", "rules")
	if ex["generated"] != "disable" {
		p = append(p, golangciFile+": linters.exclusions.generated must be disable (a generated header would exempt a file)")
	}
	rules, _ := ex["rules"].([]any)
	for i, r := range rules {
		rule := asMap(r)
		where := fmt.Sprintf("%s exclusions.rules[%d]", golangciFile, i)
		p = append(p, onlyKeys(where, rule, "path", "linters")...)
		if rule["path"] != generatedPaths {
			p = append(p, where+": the only path that may be excluded is the generated output: "+generatedPaths)
		}
		names := asStrings(rule["linters"])
		if len(names) == 0 || slices.Contains(names, "layers") {
			p = append(p, where+`: must list linters and may not list "layers"`)
		}
	}
	return p
}

var golangciVersion = regexp.MustCompile(`(?m)^\s*github\.com/golangci/golangci-lint/v2\s+(v\S+)`)

// checkCustomGcl fails unless the custom build has the layers plugin and the version pinned in tools.mod.
func checkCustomGcl(fsys fs.FS) []string {
	cfg, err := readYAML(fsys, customGclFile)
	if err != nil {
		return []string{err.Error()}
	}
	var p []string
	mod, err := fs.ReadFile(fsys, "tools.mod")
	if err != nil {
		return []string{"tools.mod: " + err.Error()}
	}
	if m := golangciVersion.FindSubmatch(mod); m == nil || cfg["version"] != string(m[1]) {
		p = append(p, customGclFile+": version must equal the golangci-lint version of tools.mod")
	}
	p = append(p, onlyKeys(customGclFile, cfg, "version", "name", "destination", "plugins")...)
	if cfg["name"] != "custom-gcl" || cfg["destination"] != "./bin" {
		p = append(p, customGclFile+": name must be custom-gcl and destination ./bin")
	}
	plugins, _ := cfg["plugins"].([]any)
	if len(plugins) != 1 || asMap(plugins[0])["module"] != pluginModule || asMap(plugins[0])["path"] != "./tools/layers" {
		p = append(p, customGclFile+": plugins must be exactly the layers module at ./tools/layers")
	}
	return p
}

// checkMakefile fails when `make lint` does not run the custom binary, with and without the testbuild tag.
func checkMakefile(fsys fs.FS) []string {
	mk, err := fs.ReadFile(fsys, "Makefile")
	if err != nil {
		return []string{"Makefile: " + err.Error()}
	}
	var p []string
	for _, want := range []string{"LINT := ./bin/custom-gcl", "$(LINT) run ./...", "$(LINT) run --build-tags testbuild ./...", "go run ./tools/sqlccheck"} {
		if !strings.Contains(string(mk), want) {
			p = append(p, "Makefile: missing "+strconv.Quote(want))
		}
	}
	return p
}

var (
	knownOS   = "aix|android|darwin|dragonfly|freebsd|hurd|illumos|ios|js|linux|nacl|netbsd|openbsd|plan9|solaris|wasip1|windows|zos"
	knownArch = "386|amd64|amd64p32|arm|armbe|arm64|arm64be|loong64|mips|mipsle|mips64|mips64le|mips64p32|mips64p32le|ppc|ppc64|ppc64le|riscv|riscv64|s390|s390x|sparc|sparc64|wasm"
	platform  = regexp.MustCompile(`_(` + knownOS + `|` + knownArch + `)(_(` + knownArch + `))?\.go$`)
)

// checkSources scans the Go files for what the linter cannot see: constraints other than testbuild, GOOS and GOARCH
// file names, cgo, and *_sqlc.go files that sqlc does not generate. Test files, testdata and nested modules are skipped.
func checkSources(fsys fs.FS, sqlcAllowed map[string]bool) []string {
	var p []string
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != "." && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") || d.Name() == "bin" || hasGoMod(fsys, name)) {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			p = append(p, checkFile(fsys, name, sqlcAllowed)...)
		}
		return nil
	})
	if err != nil {
		p = append(p, "scan Go files: "+err.Error())
	}
	return p
}

func hasGoMod(fsys fs.FS, dir string) bool {
	_, err := fs.Stat(fsys, path.Join(dir, "go.mod"))
	return err == nil
}

func checkFile(fsys fs.FS, name string, sqlcAllowed map[string]bool) []string {
	var p []string
	if platform.MatchString(name) {
		p = append(p, name+": a GOOS or GOARCH file name hides the file from the linter")
	}
	if strings.HasSuffix(name, "_sqlc.go") && !sqlcAllowed[name] {
		p = append(p, name+": not a file sqlc.yaml generates (an output directory, and db, models or one file per query file listed there)")
	}
	src, err := fs.ReadFile(fsys, name)
	if err != nil {
		return append(p, name+": "+err.Error())
	}
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly|parser.ParseComments)
	if err != nil {
		return append(p, name+": "+err.Error())
	}
	for _, imp := range f.Imports {
		if imp.Path.Value == `"C"` {
			p = append(p, name+": cgo is not allowed")
		}
	}
	for _, cg := range f.Comments {
		if cg.Pos() >= f.Package {
			break
		}
		for _, c := range cg.List {
			p = append(p, checkConstraint(name, c.Text)...)
		}
	}
	return p
}

// checkConstraint allows only the testbuild tag; CI lints with and without it.
func checkConstraint(name, line string) []string {
	if constraint.IsPlusBuild(line) {
		return []string{name + ": use //go:build, and only the testbuild tag"}
	}
	if !constraint.IsGoBuild(line) {
		return nil
	}
	expr, err := constraint.Parse(line)
	if err != nil {
		return []string{name + ": " + err.Error()}
	}
	if s := expr.String(); s != "testbuild" && s != "!testbuild" {
		return []string{fmt.Sprintf("%s: build constraint %q hides the file from the linter; only testbuild is allowed", name, s)}
	}
	return nil
}

// sqlcFiles returns the *_sqlc.go files that sqlc.yaml generates: db and models, and one per query file, in each
// output directory. The files that tools/sqlccheck compares byte by byte are these.
func sqlcFiles(fsys fs.FS) (map[string]bool, error) {
	cfg, err := readYAML(fsys, "sqlc.yaml")
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	entries, _ := cfg["sql"].([]any)
	for _, e := range entries {
		entry := asMap(e)
		gen := asMap(asMap(entry["gen"])["go"])
		dir, _ := gen["out"].(string)
		suffix, _ := gen["output_files_suffix"].(string)
		if dir == "" {
			return nil, fmt.Errorf("sqlc.yaml: an entry has no gen.go.out")
		}
		db, models := "db"+suffix+".go", "models"+suffix+".go"
		if v, ok := gen["output_db_file_name"].(string); ok {
			db = v
		}
		if v, ok := gen["output_models_file_name"].(string); ok {
			models = v
		}
		out[path.Join(dir, db)], out[path.Join(dir, models)] = true, true
		queries := asStrings(entry["queries"])
		if q, ok := entry["queries"].(string); ok {
			queries = []string{q}
		}
		for _, q := range queries {
			out[path.Join(dir, path.Base(q)+suffix+".go")] = true
		}
	}
	return out, nil
}
