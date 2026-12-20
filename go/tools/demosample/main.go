// Command demosample builds the sample data of the demo agent: one OTLP/JSON ExportTraceServiceRequest, gzipped, at
// internal/demoagent/sample/demo.otlp.json.gz. The scenario is a support assistant (trix) of a fictional logistics
// company, and it is deterministic: a seeded generator, no wall clock. Times are milliseconds from the start of the
// fixture (1970-01-01T00:00:00Z); the loader shifts them so that the data ends a few minutes before the load.
//
// Usage, from go/:
//
//	go run ./tools/demosample          write the file
//	go run ./tools/demosample -check   regenerate in memory and compare with the file (exit 1 on a difference)
package main

import (
	"bytes"
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultOut     = "internal/demoagent/sample/demo.otlp.json.gz"
	semconvFile    = "internal/semconv/VERSION"
	defaultSemconv = "0.6.0"
	seed           = 0x7e57ab1e
	// lastDay is the last day of the sample (day 0 is the first).
	lastDay = 6
)

func main() {
	out := flag.String("out", defaultOut, "path of the gzipped sample")
	check := flag.Bool("check", false, "compare the regenerated JSON with the file instead of writing it")
	semconv := flag.String("semconv", "", "semantic conventions version to embed (default: the semconv line of "+semconvFile+", else "+defaultSemconv+")")
	flag.Parse()
	if err := run(*out, *check, semconvVersion(*semconv)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(out string, check bool, semconv string) error {
	doc, count := buildJSON(semconv)
	if check {
		return compareWithFile(out, doc)
	}
	packed, err := gzipBytes(doc)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	if err := os.WriteFile(out, packed, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", out, err)
	}
	fmt.Printf("demosample: %d spans, %d KB json, %s\n", count, len(doc)/1024, out)
	return nil
}

// semconvVersion is the flag value when set, else the semconv line of the VERSION file, else the default.
func semconvVersion(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	data, err := os.ReadFile(semconvFile)
	if err != nil {
		return defaultSemconv
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if version, found := strings.CutPrefix(line, "semconv:"); found && strings.TrimSpace(version) != "" {
			return strings.TrimSpace(version)
		}
	}
	return defaultSemconv
}

// buildJSON generates the sample and returns its compact JSON and the number of spans.
func buildJSON(semconv string) ([]byte, int) {
	r := newRng(seed)
	spans, index := ingestionSpans(r)
	spans = append(spans, conversationSpans(r, index)...)
	spans = append(spans, trafficSpans(r, lastDay)...)
	return []byte(encode(toRequest(spans, semconv))), len(spans)
}

// gzipBytes compresses at level 9 with a fixed header (no name, zero modification time), so the same input always
// gives the same bytes.
func gzipBytes(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("gzip writer: %w", err)
	}
	if _, err := zw.Write(data); err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	return buf.Bytes(), nil
}

func readGzip(path string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("open directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open(filepath.Base(path))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = file.Close() }()
	zr, err := gzip.NewReader(file)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return data, nil
}

// compareWithFile fails when the decompressed content of path differs from doc.
func compareWithFile(path string, doc []byte) error {
	want, err := readGzip(path)
	if err != nil {
		return err
	}
	if bytes.Equal(want, doc) {
		fmt.Printf("demosample: %s is up to date (%d bytes of json)\n", path, len(doc))
		return nil
	}
	offset := 0
	for offset < len(want) && offset < len(doc) && want[offset] == doc[offset] {
		offset++
	}
	return fmt.Errorf("%s is stale: first difference at byte %d (file %d bytes, generated %d); run make demo-sample", path, offset, len(want), len(doc))
}
