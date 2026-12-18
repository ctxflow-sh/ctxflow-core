package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var licenseFile = regexp.MustCompile(`(?i)^(licen[sc]e|copying|notice)([-_.].*)?$`)

// goComponents lists the modules linked into the binary (`go version -m`) with the licence files of the module cache.
func goComponents(binary string) ([]component, error) {
	out, err := exec.Command("go", "version", "-m", binary).Output()
	if err != nil {
		return nil, fmt.Errorf("go version -m %s: %w", binary, err)
	}
	cache, err := goEnv("GOMODCACHE")
	if err != nil {
		return nil, err
	}
	var comps []component
	for _, m := range parseModules(string(out)) {
		text, err := readLicenses(filepath.Join(cache, escapeModulePath(m.path)+"@"+m.version))
		if err != nil {
			return nil, fmt.Errorf("%s@%s: %w", m.path, m.version, err)
		}
		c := component{name: m.path, version: m.version, license: detectLicense(text), text: text}
		if err := checkPolicy(c); err != nil {
			return nil, err
		}
		comps = append(comps, c)
	}
	sort.Slice(comps, func(i, j int) bool { return comps[i].name < comps[j].name })
	std, err := goRuntimeComponent(binary)
	if err != nil {
		return nil, err
	}
	return append([]component{std}, comps...), nil
}

type goModule struct{ path, version string }

// parseModules reads the `dep` lines of `go version -m`; a `=>` line replaces the module before it.
func parseModules(out string) []goModule {
	var mods []goModule
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Split(strings.TrimSpace(sc.Text()), "\t")
		switch {
		case len(f) >= 3 && f[0] == "dep":
			mods = append(mods, goModule{path: f[1], version: f[2]})
		case len(f) >= 3 && f[0] == "=>" && len(mods) > 0:
			mods[len(mods)-1] = goModule{path: f[1], version: f[2]}
		}
	}
	return mods
}

// escapeModulePath is the module cache encoding: an upper case letter becomes "!" and its lower case.
func escapeModulePath(path string) string {
	var b strings.Builder
	for _, r := range path {
		if unicode.IsUpper(r) {
			b.WriteRune('!')
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

func goEnv(name string) (string, error) {
	out, err := exec.Command("go", "env", name).Output()
	if err != nil {
		return "", fmt.Errorf("go env %s: %w", name, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// readLicenses joins the licence files at the root of dir; it fails when there is none.
func readLicenses(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("not in the module cache: %w", err)
	}
	var parts []string
	for _, e := range entries {
		if e.IsDir() || !licenseFile.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Clean(filepath.Join(dir, e.Name())))
		if err != nil {
			return "", err
		}
		parts = append(parts, strings.TrimSpace(string(b)))
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("no licence file found")
	}
	return strings.Join(parts, "\n\n"), nil
}

var licenseMarks = []struct{ id, mark string }{
	{"Apache-2.0", "Apache License"},
	{"MPL-2.0", "Mozilla Public License"},
	{"ISC", "ISC License"},
	{"BSD", "Redistribution and use in source and binary forms"},
	{"MIT", "Permission is hereby granted, free of charge"},
}

// detectLicense names a licence text by its wording, for the listing only; the policy reads the text itself.
func detectLicense(text string) string {
	for _, l := range licenseMarks {
		if bytes.Contains([]byte(text), []byte(l.mark)) {
			return l.id
		}
	}
	return "see text"
}

// goRuntimeComponent is the Go standard library and runtime linked into the binary, under the licence of the toolchain.
func goRuntimeComponent(binary string) (component, error) {
	out, err := exec.Command("go", "version", binary).Output()
	if err != nil {
		return component{}, fmt.Errorf("go version %s: %w", binary, err)
	}
	f := strings.Fields(string(out))
	if len(f) < 2 {
		return component{}, fmt.Errorf("go version %s: unexpected output %q", binary, out)
	}
	root, err := goEnv("GOROOT")
	if err != nil {
		return component{}, err
	}
	text, err := readLicenses(root)
	if err != nil {
		return component{}, fmt.Errorf("toolchain licence: %w", err)
	}
	return component{name: "Go standard library", version: strings.TrimPrefix(f[len(f)-1], "go"), license: detectLicense(text), text: text}, nil
}
