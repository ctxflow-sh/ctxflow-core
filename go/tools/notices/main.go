// Command notices writes the third-party notices of the image: the Go modules linked into the ctxflow binary and the
// npm packages bundled into the web app, each with its licence text. It fails when a licence text is missing or the
// licence is copyleft. The web app must be built with `vite build --sourcemap hidden`: the source maps list the
// packages that went into the bundle.
//
// Usage: go run ./tools/notices -binary BIN -maps DIR -npm-root DIR -licenses DIR -out FILE
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	var (
		binary   = flag.String("binary", "", "built ctxflow binary (its Go modules are listed with `go version -m`)")
		maps     = flag.String("maps", "", "directory with the source maps of the web app build")
		npmRoot  = flag.String("npm-root", "", "directory whose node_modules the source map paths point into")
		licenses = flag.String("licenses", "", "directory with the static licence texts (licenses/ of the repository)")
		out      = flag.String("out", "THIRD_PARTY_NOTICES.txt", "output file")
	)
	flag.Parse()
	if *binary == "" || *maps == "" || *npmRoot == "" || *licenses == "" {
		fmt.Fprintln(os.Stderr, "usage: notices -binary BIN -maps DIR -npm-root DIR -licenses DIR [-out FILE]")
		os.Exit(2)
	}
	if err := run(*binary, *maps, *npmRoot, *licenses, *out); err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

func run(binary, maps, npmRoot, licenses, out string) error {
	goPkgs, err := goComponents(binary)
	if err != nil {
		return err
	}
	npmPkgs, err := npmComponents(maps, npmRoot, licenses)
	if err != nil {
		return err
	}
	static, err := staticSections(licenses)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	text := render(static, goPkgs, npmPkgs)
	if err := os.WriteFile(filepath.Clean(out), []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %d Go modules, %d npm packages\n", out, len(goPkgs), len(npmPkgs))
	return nil
}
