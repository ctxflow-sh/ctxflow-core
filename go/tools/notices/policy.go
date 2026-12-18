package main

import (
	"fmt"
	"regexp"
	"strings"
)

// component is one third-party package or module with the licence text that ships with it.
type component struct {
	name    string
	version string
	license string // declared (npm) or detected (Go) licence, for the listing
	text    string
}

func (c component) label() string { return fmt.Sprintf("%s@%s (%s)", c.name, c.version, c.license) }

// copyleftText matches the title of the licences the image must not carry in a linked or bundled component.
var copyleftText = regexp.MustCompile(`(?i)GNU (AFFERO |LESSER |LIBRARY )?GENERAL PUBLIC LICENSE|Server Side Public License`)

// copyleftID is the same policy for a declared SPDX id.
var copyleftID = regexp.MustCompile(`(?i)(^|[^A-Z])(A?GPL|LGPL|SSPL)`)

// noTextNeeded are the licences that need no text with the code (public domain and no-attribution licences).
var noTextNeeded = map[string]bool{"Unlicense": true, "0BSD": true, "MIT-0": true, "CC0-1.0": true}

// fallbackByLicense maps a declared licence to a standard text in licenses/, for packages that publish none.
var fallbackByLicense = map[string]string{"Apache-2.0": "Apache-2.0.txt"}

// fallbackByPackage is the same for one package (name@major) whose text carries its own copyright line.
// @vue/devtools-api 6: the LICENSE of vuejs/devtools-v6 at v6.6.4. @cfworker/json-schema 4: the LICENSE.md of cfworker/cfworker.
var fallbackByPackage = map[string]string{
	"@vue/devtools-api@6":     "MIT-vue-devtools-api.txt",
	"@cfworker/json-schema@4": "MIT-cfworker-json-schema.txt",
}

// checkPolicy fails when the component carries a copyleft licence.
func checkPolicy(c component) error {
	if copyleftID.MatchString(c.license) || copyleftText.MatchString(c.text) {
		return fmt.Errorf("%s: copyleft licence in a linked or bundled component", c.label())
	}
	return nil
}

// major returns the first dot-separated part of a version.
func major(version string) string {
	v := strings.TrimPrefix(version, "v")
	head, _, _ := strings.Cut(v, ".")
	return head
}
