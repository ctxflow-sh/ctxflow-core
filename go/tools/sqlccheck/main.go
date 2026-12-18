// Command sqlccheck regenerates the sqlc output into a temporary directory and compares the full set of *_sqlc.go
// files with the tree: a stale file, a missing file or an extra hand-written file is an error. (`sqlc diff` only
// compares the files that sqlc generates, so it would not see an extra *_sqlc.go.)
//
// Usage: go run ./tools/sqlccheck   (from go/, with the tools pinned in tools.mod)
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// tempConfigFile is the rewritten sqlc.yaml; it sits next to the real one so that the relative paths stay valid.
const tempConfigFile = ".sqlccheck.yaml"

// tempOutDir receives the regenerated output; sqlc reads an output path relative to the config file.
const tempOutDir = ".sqlccheck-out"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	tmp := tempOutDir
	if err := os.RemoveAll(tmp); err != nil {
		return fmt.Errorf("clean %s: %w", tmp, err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	cfg, outs, err := tempConfig(tmp)
	if err != nil {
		return err
	}
	if err := os.WriteFile(tempConfigFile, cfg, 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	defer func() { _ = os.Remove(tempConfigFile) }()
	cmd := exec.Command("go", "tool", "-modfile=tools.mod", "sqlc", "generate", "-f", tempConfigFile)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sqlc generate: %w", err)
	}
	var problems []string
	for _, dir := range outs {
		problems = append(problems, compare(dir, filepath.Join(tmp, dir))...)
	}
	if len(problems) > 0 {
		return fmt.Errorf("sqlc output differs from sqlc.yaml (run make sqlc):\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}

// tempConfig rewrites sqlc.yaml so that every output goes under tmp/out.
func tempConfig(tmp string) ([]byte, []string, error) {
	data, err := os.ReadFile("sqlc.yaml")
	if err != nil {
		return nil, nil, fmt.Errorf("read sqlc.yaml: %w", err)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, nil, fmt.Errorf("parse sqlc.yaml: %w", err)
	}
	var outs []string
	entries, _ := cfg["sql"].([]any)
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		gen, _ := entry["gen"].(map[string]any)
		goCfg, _ := gen["go"].(map[string]any)
		dir, _ := goCfg["out"].(string)
		if dir == "" {
			return nil, nil, errors.New("sqlc.yaml: an entry has no gen.go.out")
		}
		outs = append(outs, dir)
		goCfg["out"] = filepath.Join(tmp, dir)
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal config: %w", err)
	}
	return out, outs, nil
}

func sqlcNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "_sqlc.go") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// compare lists the differences between the committed *_sqlc.go files of dir and the regenerated ones.
func compare(dir, fresh string) []string {
	have, haveErr := sqlcNames(dir)
	want, wantErr := sqlcNames(fresh)
	if err := errors.Join(haveErr, wantErr); err != nil {
		return []string{err.Error()}
	}
	var p []string
	for _, n := range have {
		if !slices.Contains(want, n) {
			p = append(p, filepath.Join(dir, n)+": extra file, sqlc does not generate it")
		}
	}
	for _, n := range want {
		a, errA := readFile(dir, n)
		b, errB := readFile(fresh, n)
		switch {
		case errA != nil:
			p = append(p, filepath.Join(dir, n)+": missing")
		case errB != nil:
			p = append(p, filepath.Join(dir, n)+": "+errB.Error())
		case !bytes.Equal(a, b):
			p = append(p, filepath.Join(dir, n)+": stale")
		}
	}
	return p
}

func readFile(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	return fs.ReadFile(root.FS(), name)
}
