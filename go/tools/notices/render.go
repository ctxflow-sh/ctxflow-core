package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	bar  = "======================================================================"
	rule = "----------------------------------------------------------------------"
)

type section struct{ title, body string }

func (s section) String() string {
	return fmt.Sprintf("%s\n%s\n%s\n\n%s\n", bar, s.title, bar, strings.TrimSpace(s.body))
}

func staticText(dir, file string) (string, error) {
	b, err := os.ReadFile(filepath.Clean(filepath.Join(dir, file)))
	return strings.TrimSpace(string(b)), err
}

// staticSections are the notices of what is not a package: the base image, the fonts and the copied web components.
func staticSections(licensesDir string) ([]section, error) {
	var t [4]string
	for i, f := range []string{"OFL-SpaceGrotesk.txt", "OFL-JetBrainsMono.txt", "shadcn-vue-LICENSE.txt", "shadcn-ui-LICENSE.txt"} {
		text, err := staticText(licensesDir, f)
		if err != nil {
			return nil, err
		}
		t[i] = text
	}
	sep := "\n\n" + rule + "\n\n"
	return []section{
		{"ctxflow-core: third-party notices", `ctxflow-core includes the third-party software listed below. Each component is
licensed under its own terms, which prevail for that component. This file is generated
at image build time (go/tools/notices).

Alpine Linux (in the image, not in this file)
  The image is based on alpine and adds postgresql-client. The installed packages,
  versions and licences are listed in /licenses/apk-packages.txt of the image. Several
  are GPL or LGPL (for example busybox, apk-tools, alpine-baselayout and readline, which
  psql uses). They are separate programs and are not linked with ctxflow code. The
  corresponding source of each package is in the Alpine aports repository
  (https://gitlab.alpinelinux.org/alpine/aports) at the release branch of the base image
  and at https://dl-cdn.alpinelinux.org/alpine/.`},
		{"Fonts (SIL Open Font License 1.1)", "Space Grotesk and JetBrains Mono, self-hosted as woff2 files in the web app (bundled from the @fontsource packages).\n\n" + t[0] + sep + t[1]},
		{"Copied sources", "shadcn-vue components in app/src/components/ui (MIT), derived from shadcn/ui (MIT).\n\n" + t[2] + sep + t[3]},
	}, nil
}

// group is a set of components that share one licence text.
type group struct {
	text  string
	comps []component
}

// groupByText joins the components with the same licence text, in the order of their first member.
func groupByText(comps []component) []group {
	index := map[[32]byte]int{}
	var groups []group
	for _, c := range comps {
		k := sha256.Sum256([]byte(c.text))
		i, ok := index[k]
		if !ok {
			i = len(groups)
			index[k] = i
			groups = append(groups, group{text: c.text})
		}
		groups[i].comps = append(groups[i].comps, c)
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].comps[0].name < groups[j].comps[0].name })
	return groups
}

func renderGroups(title string, comps []component) []string {
	parts := []string{section{fmt.Sprintf("%s (%d)", title, len(comps)), "Components with the same licence text are grouped."}.String()}
	for _, g := range groupByText(comps) {
		labels := make([]string, len(g.comps))
		for i, c := range g.comps {
			labels[i] = c.label()
		}
		parts = append(parts, strings.Join(labels, "\n")+"\n\n"+g.text+"\n\n"+rule+"\n")
	}
	return parts
}

func render(static []section, goComps, npmComps []component) string {
	var parts []string
	for _, s := range static {
		parts = append(parts, s.String())
	}
	parts = append(parts, renderGroups("Go modules linked into the ctxflow binary", goComps)...)
	parts = append(parts, renderGroups("npm packages bundled into the web app", npmComps)...)
	return strings.Join(parts, "\n")
}
