// Command quality is the ratchet of the Go code: it counts the metrics and
// compares them with quality-baseline.json in the root. It also runs the guards of guard.go (the linter
// configuration and the sources the linter cannot see). A metric that rose fails the run;
// a baseline above the actual value fails it too, so the file only goes down.
//
// The metrics are the suppression directives (nolint, nosec, lint-ignore), `dupl`, the number of clone groups of
// at least 50 tokens in the hand-written Go code of the core (dupl.go), and `dupl-integration`, the same count over
// the integration test module (go/integration, tests and license stub included).
//
// Usage: go run ./tools/quality [-root .] [-update] [-human]
//
// With -update, every metric that fell is lowered in the baseline and the file is written back.
// The flag never raises a metric: a rise still fails the run.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
)

type baseline struct {
	Metrics map[string]int `json:"metrics"`
}

const baselineFile = "quality-baseline.json"

// The directive names are split so that this file does not count itself.
var directives = map[string]*regexp.Regexp{
	"nolint":      regexp.MustCompile(`(//|/\*)\s*no` + `lint\b`),
	"nosec":       regexp.MustCompile(`(//|/\*).*#no` + `sec\b`),
	"lint-ignore": regexp.MustCompile(`(//|/\*)\s*lint:(file-)?ig` + `nore\b`),
}

func main() {
	root := flag.String("root", ".", "root of the Go module")
	update := flag.Bool("update", false, "lower the baseline of every metric that fell")
	human := flag.Bool("human", false, "report the CTE names and aliases of the SQL files that carry a taxonomy code or a numbered variant")
	flag.Parse()
	if *human {
		if err := runHuman(*root); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(*root, *update); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// runHuman is the SQL half of `make human-check`: it lists the names that are not human and fails when there are any.
func runHuman(root string) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("open %s: %w", root, err)
	}
	defer func() { _ = r.Close() }()
	problems, err := humanSQLProblems(r.FS())
	if err != nil {
		return err
	}
	for _, p := range problems {
		fmt.Println(p)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d SQL names are not human", len(problems))
	}
	return nil
}

func run(root string, update bool) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("open %s: %w", root, err)
	}
	defer func() { _ = r.Close() }()
	fsys := r.FS()

	data, err := fs.ReadFile(fsys, baselineFile)
	if err != nil {
		return fmt.Errorf("read baseline: %w", err)
	}
	var base baseline
	if err := json.Unmarshal(data, &base); err != nil {
		return fmt.Errorf("parse baseline: %w", err)
	}
	actual, err := countDirectives(fsys)
	if err != nil {
		return err
	}
	if actual["dupl"], err = countClones(fsys, root, duplScope{}); err != nil {
		return err
	}
	if actual["dupl-integration"], err = countClones(fsys, root, duplScope{inModule: true}); err != nil {
		return err
	}

	var problems []string
	names := make([]string, 0, len(actual))
	for name := range actual {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		want, ok := base.Metrics[name]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s: missing from the baseline (actual %d)", name, actual[name]))
		case actual[name] > want:
			problems = append(problems, fmt.Sprintf("%s rose: baseline %d, actual %d", name, want, actual[name]))
		case actual[name] < want && update:
			fmt.Printf("%s: %d -> %d (lowered)\n", name, want, actual[name])
			base.Metrics[name] = actual[name]
		case actual[name] < want:
			problems = append(problems, fmt.Sprintf("%s fell: baseline %d, actual %d; run make quality-update", name, want, actual[name]))
		default:
			fmt.Printf("%s: %d (ok)\n", name, actual[name])
		}
	}
	if update {
		if err := writeBaseline(r, base); err != nil {
			return err
		}
	}
	problems = append(problems, guardProblems(fsys)...)
	if len(problems) > 0 {
		return fmt.Errorf("quality ratchet failed:\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}

// writeBaseline writes base back to the baseline file, indented as Prettier keeps it.
func writeBaseline(r *os.Root, base baseline) error {
	data, err := json.MarshalIndent(base, "", "  ")
	if err != nil {
		return fmt.Errorf("encode baseline: %w", err)
	}
	if err := r.WriteFile(baselineFile, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write baseline: %w", err)
	}
	return nil
}

// countDirectives counts the lint-suppression directives in the Go files of fsys.
func countDirectives(fsys fs.FS) (map[string]int, error) {
	counts := make(map[string]int, len(directives))
	for name := range directives {
		counts[name] = 0
	}
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		body, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		for name, re := range directives {
			counts[name] += len(re.FindAll(body, -1))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan Go files: %w", err)
	}
	return counts, nil
}
