package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// npmComponents lists the npm packages that have code in the web app bundle, from the source maps of the build, with
// the licence text of the installed package.
func npmComponents(mapsDir, npmRoot, licensesDir string) ([]component, error) {
	dirs, err := bundledPackageDirs(mapsDir)
	if err != nil {
		return nil, err
	}
	var comps []component
	for _, rel := range dirs {
		c, err := npmComponent(filepath.Join(npmRoot, rel), licensesDir)
		if err != nil {
			return nil, err
		}
		if err := checkPolicy(c); err != nil {
			return nil, err
		}
		comps = append(comps, c)
	}
	sort.Slice(comps, func(i, j int) bool {
		if comps[i].name != comps[j].name {
			return comps[i].name < comps[j].name
		}
		return comps[i].version < comps[j].version
	})
	return comps, nil
}

// bundledPackageDirs returns the package directories (relative to the npm root, deduplicated) that the source maps
// under dir point into. It fails when there is no map: the web app was not built with `--sourcemap hidden`.
func bundledPackageDirs(dir string) ([]string, error) {
	set := map[string]bool{}
	maps := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".map") {
			return err
		}
		maps++
		return collectSources(path, set)
	})
	if err != nil {
		return nil, err
	}
	if maps == 0 {
		return nil, fmt.Errorf("%s: no source map; build the web app with `vite build --sourcemap hidden`", dir)
	}
	dirs := make([]string, 0, len(set))
	for d := range set {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	return dirs, nil
}

func collectSources(mapFile string, set map[string]bool) error {
	b, err := os.ReadFile(mapFile)
	if err != nil {
		return err
	}
	var m struct {
		Sources []string `json:"sources"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("%s: %w", mapFile, err)
	}
	for _, s := range m.Sources {
		if d, ok := packageDirOfSource(s); ok {
			set[d] = true
		}
	}
	return nil
}

// packageDirOfSource cuts a source path at the package directory: the text up to the name after the last
// `node_modules/`, from the first `node_modules/` on (so a pnpm store path stays whole).
func packageDirOfSource(source string) (string, bool) {
	first := strings.Index(source, "node_modules/")
	last := strings.LastIndex(source, "node_modules/")
	if first < 0 {
		return "", false
	}
	rest := strings.Split(source[last+len("node_modules/"):], "/")
	n := 1
	if strings.HasPrefix(rest[0], "@") {
		n = 2
	}
	if strings.HasPrefix(rest[0], ".") || len(rest) <= n {
		return "", false
	}
	return source[first:last+len("node_modules/")] + strings.Join(rest[:n], "/"), true
}

type manifest struct {
	Name     string          `json:"name"`
	Version  string          `json:"version"`
	License  json.RawMessage `json:"license"`
	Licenses []struct {
		Type string `json:"type"`
	} `json:"licenses"`
}

// declared returns the licence a package.json declares: a string, a {type} object or the legacy `licenses` array.
func (m manifest) declared() string {
	var s string
	if json.Unmarshal(m.License, &s) == nil && s != "" {
		return s
	}
	var o struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(m.License, &o) == nil && o.Type != "" {
		return o.Type
	}
	if len(m.Licenses) > 0 && m.Licenses[0].Type != "" {
		return m.Licenses[0].Type
	}
	return "UNKNOWN"
}

func npmComponent(dir, licensesDir string) (component, error) {
	b, err := os.ReadFile(filepath.Clean(filepath.Join(dir, "package.json")))
	if err != nil {
		return component{}, fmt.Errorf("a bundled package is not installed: %w", err)
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return component{}, fmt.Errorf("%s: %w", dir, err)
	}
	c := component{name: m.Name, version: m.Version, license: m.declared()}
	if c.license == "UNKNOWN" {
		return component{}, fmt.Errorf("%s: no licence declared in package.json", c.label())
	}
	c.text, err = npmLicenseText(dir, c, licensesDir)
	return c, err
}

// npmLicenseText reads the licence files of the package. A package that publishes none gets a fallback text from
// licenses/, or a one-line note when its licence needs no text; otherwise the build fails.
func npmLicenseText(dir string, c component, licensesDir string) (string, error) {
	if text, err := readLicenses(dir); err == nil {
		return text, nil
	}
	file, ok := fallbackByPackage[c.name+"@"+major(c.version)]
	if !ok {
		file, ok = fallbackByLicense[c.license]
	}
	note := fmt.Sprintf("No licence file is published in this package. Declared licence: %s.", c.license)
	switch {
	case ok:
		text, err := os.ReadFile(filepath.Clean(filepath.Join(licensesDir, file)))
		return note + "\n\n" + strings.TrimSpace(string(text)), err
	case noTextNeeded[c.license]:
		return note, nil
	}
	return "", fmt.Errorf("%s: no licence file found; add a fallback text in licenses/ and policy.go", c.label())
}
