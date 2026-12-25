// Command semconvsync copies the generated semantic conventions and the SDK conformance goldens from ctxflow-edge into
// the core: go/internal/semconv (generated.go, attributes.schema.json, VERSION) and tests/fixtures/conformance.
//
// Usage, from go/ (see `make semconv-sync`; a relative -local path is relative to the directory you run it from):
//
//	semconvsync <ref>                        ref is a tag, branch or sha, read from GitHub
//	semconvsync -local <path> [-ref <ref>]   a local ctxflow-edge checkout; the files are read from git at <ref>
//	                                         (default HEAD), so the result is reproducible and the working tree is ignored
//
// generated.go holds the attribute names and enum values the core reads (the lists below), written as Go constants.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	repo         = "ctxflow-sh/ctxflow-edge"
	sourceTS     = "packages/semconv/generated/ts/semconv.ts"
	sourceSchema = "packages/semconv/src/ctxflow_semconv/schema/ctxflow-attributes.schema.json"
	sourceRAG    = "conformance/scenarios/rag-turn.golden.json"
	sourcePipe   = "conformance/scenarios/pipeline.golden.json"
)

// readKeys are the attribute keys the core reads, by their value in the registry.
var readKeys = []string{
	"ctxflow.agent.backend",
	"ctxflow.agent.id",
	"ctxflow.agent.name",
	"ctxflow.agent.operation",
	"ctxflow.call.graphql_type",
	"ctxflow.call.host",
	"ctxflow.call.operation",
	"ctxflow.call.pair_id",
	"ctxflow.call.port",
	"ctxflow.call.protocol",
	"ctxflow.call.scheme",
	"ctxflow.call.server",
	"ctxflow.call.status",
	"ctxflow.call.status_code",
	"ctxflow.call.system",
	"ctxflow.call.target",
	"ctxflow.call.target_template",
	"ctxflow.chunker_version",
	"ctxflow.conversation.id",
	"ctxflow.conversation.title",
	"ctxflow.tool.name",
	"ctxflow.data.kind",
	"ctxflow.data.operation",
	"ctxflow.data.record_ids",
	"ctxflow.data.record_versions",
	"ctxflow.data.source",
	"ctxflow.embed_model",
	"ctxflow.end_user.id",
	"ctxflow.id_mode",
	"ctxflow.ingest.operation",
	"ctxflow.llm.model",
	"ctxflow.llm.operation",
	"ctxflow.llm.provider",
	"ctxflow.llm.tokens.cache_read",
	"ctxflow.llm.tokens.cache_write",
	"ctxflow.llm.tokens.input",
	"ctxflow.llm.tokens.output",
	"ctxflow.llm.tokens.reasoning",
	"ctxflow.observe.chunk_id",
	"ctxflow.observe.config_version",
	"ctxflow.observe.etag",
	"ctxflow.observe.event_id",
	"ctxflow.observe.index",
	"ctxflow.observe.last_modified",
	"ctxflow.observe.level",
	"ctxflow.observe.observed_at",
	"ctxflow.observe.op",
	"ctxflow.observe.poll_interval_s",
	"ctxflow.observe.resync",
	"ctxflow.observe.since",
	"ctxflow.observe.size",
	"ctxflow.observe.source",
	"ctxflow.observe.text_hash",
	"ctxflow.observe.version",
	"ctxflow.pipeline.id",
	"ctxflow.pipeline.name",
	"ctxflow.pipeline.parent_id",
	"ctxflow.prompt.name",
	"ctxflow.prompt.version",
	"ctxflow.retrieval.item_hashes",
	"ctxflow.retrieval.item_ids",
	"ctxflow.retrieval.item_metadata",
	"ctxflow.retrieval.item_scores",
	"ctxflow.retrieval.item_verifiable",
	"ctxflow.selection.input_hashes",
	"ctxflow.selection.input_ids",
	"ctxflow.selection.input_metadata",
	"ctxflow.selection.input_scores",
	"ctxflow.selection.name",
	"ctxflow.selection.reason",
	"ctxflow.source_hash",
	"ctxflow.source_id",
	"ctxflow.source_modified_at",
	"ctxflow.source_title",
	"ctxflow.source_version",
	"ctxflow.step.attempt",
	"ctxflow.step.input_basis",
	"ctxflow.step.input_hashes",
	"ctxflow.step.input_ids",
	"ctxflow.step.input_kinds",
	"ctxflow.step.name",
	"ctxflow.step.output_basis",
	"ctxflow.step.output_derived_counts",
	"ctxflow.step.output_derived_from",
	"ctxflow.step.output_hashes",
	"ctxflow.step.output_ids",
	"ctxflow.step.output_kinds",
	"ctxflow.step.truncated",
	"ctxflow.tool.call_id",
	"ctxflow.tool.kind",
	"ctxflow.tool.status",
}

// readEnums are the enumerations of the registry whose values the core reads; the Go names start with the enumeration name.
var readEnums = []string{"AgentOperation", "ArtifactBasis", "IngestOperation", "LlmOperation", "ToolKind"}

var (
	constLine   = regexp.MustCompile(`^export const ([A-Z][A-Z0-9_]*) = "([^"]*)";`)
	enumOpen    = regexp.MustCompile(`^export const (\w+) = \{$`)
	enumMember  = regexp.MustCompile(`^\s+([A-Z][A-Z0-9_]*): "([^"]*)",$`)
	versionLine = regexp.MustCompile(`SEMCONV_VERSION\s*=\s*"([^"]+)"`)
	hexSHA      = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// source reads a file of ctxflow-edge at a commit.
type source interface {
	// read returns the file at path.
	read(ctx context.Context, path string) ([]byte, error)
}

// localSource reads from a local checkout, through git at a commit.
type localSource struct{ dir, sha string }

func (l localSource) read(ctx context.Context, path string) ([]byte, error) {
	return gitObject(ctx, l.dir, l.sha+":"+path)
}

// gitObject reads one object of the repository in dir. The object name goes in on standard input, so no argument of the
// command depends on the input (a name that starts with `-` cannot become an option either).
func gitObject(ctx context.Context, dir, name string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", "cat-file", "--batch")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(name + "\n")
	out, err := output(cmd)
	if err != nil {
		return nil, err
	}
	header, body, _ := bytes.Cut(out, []byte("\n"))
	fields := strings.Fields(string(header))
	if len(fields) != 3 {
		return nil, fmt.Errorf("git has no object %q", name)
	}
	size, err := strconv.Atoi(fields[2])
	if err != nil || size < 0 || size > len(body) {
		return nil, fmt.Errorf("unexpected git output for %q", name)
	}
	return body[:size], nil
}

// gitCommit returns the commit sha that ref names in the repository in dir.
func gitCommit(ctx context.Context, dir, ref string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "cat-file", "--batch-check")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(ref + "^{commit}\n")
	out, err := output(cmd)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(out))
	if len(fields) != 3 || fields[1] != "commit" {
		return "", fmt.Errorf("%q is not a commit of %s", ref, dir)
	}
	return fields[0], nil
}

// githubAPI and githubRaw are the hosts that serve the public ctxflow-edge repository.
const (
	githubAPI = "https://api.github.com"
	githubRaw = "https://raw.githubusercontent.com"
)

// remoteSource reads from GitHub over HTTPS.
type remoteSource struct{ sha string }

func (r remoteSource) read(ctx context.Context, path string) ([]byte, error) {
	return httpGet(ctx, githubRaw+"/"+repo+"/"+r.sha+"/"+path)
}

// httpGet returns the body of a GET. A GITHUB_TOKEN or GH_TOKEN in the environment is sent, which lifts the rate limit.
func httpGet(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if token := os.Getenv(name); token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
			break
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", rawURL, resp.Status)
	}
	return body, nil
}

// output runs a command and returns its standard output; the error carries its standard error.
func output(cmd *exec.Cmd) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("`%s` is not installed or not in PATH", cmd.Args[0])
		}
		return nil, fmt.Errorf("%s failed: %w: %s", strings.Join(cmd.Args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// resolve returns the commit sha of ref, and the source that reads files at it.
func resolve(ctx context.Context, local, ref string) (string, source, error) {
	if local != "" {
		sha, err := gitCommit(ctx, local, ref)
		return sha, localSource{dir: local, sha: sha}, err
	}
	out, err := httpGet(ctx, githubAPI+"/repos/"+repo+"/commits/"+url.PathEscape(ref))
	if err != nil {
		return "", nil, err
	}
	var commit struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(out, &commit); err != nil {
		return "", nil, err
	}
	return commit.SHA, remoteSource{sha: commit.SHA}, nil
}

// registry is what the TypeScript registry file declares: attribute keys and enumerations.
type registry struct {
	version string
	keys    map[string]bool
	enums   map[string][][2]string
}

// parseRegistry reads the TypeScript file generated from the registry.
func parseRegistry(ts []byte) (registry, error) {
	r := registry{keys: map[string]bool{}, enums: map[string][][2]string{}}
	if m := versionLine.FindSubmatch(ts); m != nil {
		r.version = string(m[1])
	}
	if r.version == "" {
		return r, errors.New("SEMCONV_VERSION not found in semconv.ts")
	}
	current := ""
	for line := range strings.SplitSeq(string(ts), "\n") {
		switch {
		case current != "":
			if line == "} as const;" {
				current = ""
			} else if m := enumMember.FindStringSubmatch(line); m != nil {
				r.enums[current] = append(r.enums[current], [2]string{m[1], m[2]})
			}
		case enumOpen.MatchString(line):
			current = enumOpen.FindStringSubmatch(line)[1]
			r.enums[current] = nil
		default:
			if m := constLine.FindStringSubmatch(line); m != nil {
				r.keys[m[2]] = true
			}
		}
	}
	return r, nil
}

// pascal turns snake_case words into PascalCase; the words id and ids are ID and IDs, the other words are not initialisms.
func pascal(words []string) string {
	var b strings.Builder
	for _, w := range words {
		switch {
		case w == "id":
			b.WriteString("ID")
		case w == "ids":
			b.WriteString("IDs")
		case w != "":
			b.WriteString(strings.ToUpper(w[:1]) + strings.ToLower(w[1:]))
		}
	}
	return b.String()
}

// keyName is the Go name of an attribute key.
func keyName(key string) string {
	// Two keys do not follow from the key: the usage counters of an LLM call, and the one tool name that also
	// carries the vendor prefix (a plain ToolName would be ambiguous next to the registry's `tool.name`).
	if key == "ctxflow.tool.name" {
		return "CtxflowToolName"
	}
	rest := strings.TrimPrefix(key, "ctxflow.")
	rest = strings.Replace(rest, "llm.tok"+"ens.", "llm.usage.", 1)
	return pascal(strings.FieldsFunc(rest, func(r rune) bool { return r == '.' || r == '_' }))
}

// goSource writes generated.go for a registry.
func goSource(r registry) ([]byte, error) {
	type constant struct{ name, value string }
	var keys, values []constant
	for _, key := range readKeys {
		if !r.keys[key] {
			return nil, fmt.Errorf("the registry has no attribute %q", key)
		}
		keys = append(keys, constant{keyName(key), key})
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].name < keys[j].name })
	enums := append([]string(nil), readEnums...)
	sort.Strings(enums)
	for _, enum := range enums {
		members, ok := r.enums[enum]
		if !ok {
			return nil, fmt.Errorf("the registry has no enumeration %q", enum)
		}
		for _, m := range members {
			values = append(values, constant{enum + pascal(strings.Split(strings.ToLower(m[0]), "_")), m[1]})
		}
	}
	var b strings.Builder
	b.WriteString("package semconv\n\n// Attribute names and enum values of the ctxflow semantic conventions that the span projection reads. Taken from the semantic\n")
	fmt.Fprintf(&b, "// conventions at semconv %s.\n\n// Attribute keys.\nconst (\n", r.version)
	for _, c := range keys {
		fmt.Fprintf(&b, "\t%s = %q\n", c.name, c.value)
	}
	b.WriteString(")\n\n// Values of the enumerated attributes.\nconst (\n")
	for _, c := range values {
		fmt.Fprintf(&b, "\t%s = %q\n", c.name, c.value)
	}
	b.WriteString(")\n")
	return format.Source([]byte(b.String()))
}

// contentHash is a digest of what the core's semconv code depends on: the generated Go source and the attribute schema,
// both with the registry version taken out, so a release that only bumps the version keeps the same hash.
func contentHash(r registry, schema []byte) (string, error) {
	neutral := r
	neutral.version = "VERSION"
	code, err := goSource(neutral)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	sum.Write(code)
	sum.Write([]byte{0})
	sum.Write(bytes.ReplaceAll(schema, []byte(":"+r.version+":"), []byte(":VERSION:")))
	return "sha256:" + hex.EncodeToString(sum.Sum(nil)), nil
}

// hasResourceSpans reports whether a golden is a JSON object with a resourceSpans list.
func hasResourceSpans(body []byte) bool {
	var doc struct {
		ResourceSpans []json.RawMessage `json:"resourceSpans"`
	}
	return json.Unmarshal(body, &doc) == nil && doc.ResourceSpans != nil
}

// schemaID returns the $id of the attribute schema.
func schemaID(body []byte) (string, error) {
	var doc struct {
		ID string `json:"$id"`
	}
	err := json.Unmarshal(body, &doc)
	return doc.ID, err
}

// fetched is every file read from the registry repository.
type fetched struct{ ts, schema, rag, pipeline []byte }

func fetch(ctx context.Context, src source) (fetched, error) {
	var f fetched
	for _, item := range []struct {
		path string
		into *[]byte
	}{{sourceTS, &f.ts}, {sourceSchema, &f.schema}, {sourceRAG, &f.rag}, {sourcePipe, &f.pipeline}} {
		body, err := src.read(ctx, item.path)
		if err != nil {
			return f, err
		}
		*item.into = body
	}
	return f, nil
}

// outputFiles checks that the files agree on one version and returns what to write, VERSION last, by path under root.
func outputFiles(f fetched, ref, sha string) ([][2]string, [][]byte, error) {
	r, err := parseRegistry(f.ts)
	if err != nil {
		return nil, nil, err
	}
	id, err := schemaID(f.schema)
	if err != nil || !strings.Contains(id, ":"+r.version+":") {
		return nil, nil, fmt.Errorf("schema $id (%s) does not contain version %s", id, r.version)
	}
	if !hasResourceSpans(f.rag) || !hasResourceSpans(f.pipeline) {
		return nil, nil, errors.New("a conformance golden has no resourceSpans")
	}
	code, err := goSource(r)
	if err != nil {
		return nil, nil, err
	}
	hash, err := contentHash(r, f.schema)
	if err != nil {
		return nil, nil, err
	}
	version := fmt.Sprintf("ref: %s\nsha: %s\nsemconv: %s\ncontent: %s\nrepo: %s\n", ref, sha, r.version, hash, repo)
	paths := [][2]string{
		{"go/internal/semconv", "generated.go"},
		{"go/internal/semconv", "attributes.schema.json"},
		{"tests/fixtures/conformance", "rag-turn.golden.json"},
		{"tests/fixtures/conformance", "pipeline.golden.json"},
		{"go/internal/semconv", "VERSION"},
	}
	return paths, [][]byte{code, f.schema, f.rag, f.pipeline, []byte(version)}, nil
}

// write puts every file in place: all to .tmp first, then renamed, so a failure leaves the old set.
func write(root string, paths [][2]string, bodies [][]byte) error {
	for i, p := range paths {
		if err := os.WriteFile(filepath.Join(root, p[0], p[1]+".tmp"), bodies[i], 0o600); err != nil {
			return err
		}
	}
	for _, p := range paths {
		target := filepath.Join(root, p[0], p[1])
		if err := os.Rename(target+".tmp", target); err != nil {
			return err
		}
		fmt.Printf("wrote %s/%s\n", p[0], p[1])
	}
	return nil
}

// isControl reports whether r is a C0 control character (0x00-0x1f) or DEL.
func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("semconvsync", flag.ContinueOnError)
	local := fs.String("local", "", "path of a local ctxflow-edge checkout")
	ref := fs.String("ref", "HEAD", "with -local: the ref to read")
	root := fs.String("root", "..", "root of the repository")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *local == "" {
		if fs.NArg() != 1 {
			return errors.New("missing <ref>. Usage: semconvsync <tag|branch|sha> | -local <path> [-ref <ref>]")
		}
		*ref = fs.Arg(0)
	}
	if strings.IndexFunc(*ref, isControl) >= 0 {
		return errors.New("ref contains control characters")
	}
	if *local != "" {
		abs, err := filepath.Abs(*local)
		if err != nil {
			return err
		}
		*local = abs
	}
	sha, src, err := resolve(ctx, *local, *ref)
	if err != nil {
		return err
	}
	if !hexSHA.MatchString(sha) {
		return errors.New("no valid 40-hex sha")
	}
	f, err := fetch(ctx, src)
	if err != nil {
		return err
	}
	paths, bodies, err := outputFiles(f, *ref, sha)
	if err != nil {
		return err
	}
	if err := write(*root, paths, bodies); err != nil {
		return err
	}
	fmt.Printf("synced %s @ %s\n", *ref, sha)
	return nil
}

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "semconvsync:", err)
		os.Exit(1)
	}
}
