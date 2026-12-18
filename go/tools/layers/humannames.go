package layers

import (
	"fmt"
	"go/ast"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/analysis"
)

// HumanNames reports what makes hand-written Go read as machine-made: product taxonomy codes in names (s4Unlock,
// rules_lineage_c6.go), numbered variants of a name (ok2 next to ok), comments that talk about the old server, and
// typographic or invisible characters in the source. It is not part of the golangci plugin yet: `make human-check`
// runs it through tools/layers/cmd/humancheck, and it joins `make lint` once the tree is clean (see ARCHITECTURE.md).
// Generated files (*_sqlc.go, the jet output, a "Code generated" header) are skipped.
var HumanNames = &analysis.Analyzer{
	Name: "humannames",
	Doc:  "reports taxonomy codes and numbered variants in names, old-server comments and odd characters in Go source",
	Run:  runHumanNames,
}

// codeToken is a taxonomy code as a whole name segment: S1..S11, C1, M3, N2.
var codeToken = regexp.MustCompile(`^[SCMNscmn][0-9]{1,2}$`)

// digitSuffix splits a name into its stem and its trailing digits.
var digitSuffix = regexp.MustCompile(`^(.*[^0-9])([0-9]+)$`)

// realTerms are the segments whose digits belong to the term: algorithms, widths, protocols, API versions.
// s3 is the AWS service; the uppercase S3 stays a taxonomy code.
var realTerms = regexp.MustCompile(`^(` +
	`sha[0-9]+|md[0-9]|crc[0-9]+|base(16|32|58|64)|utf(8|16|32)|(u?int|float|complex)[0-9]+|http[0-9]|h[23]|oauth2|x509|` +
	`ipv[46]|e2e|i18n|l10n|k8s|a11y|v[0-9]+|rfc[0-9]+|p(50|75|90|95|99)|ed25519|es(256|384|512)|rs(256|384|512)|` +
	`hs(256|384|512)|pkcs[0-9]+|uuidv?[0-9]|sha3|aes[0-9]+|gpt[0-9]+|oidc[0-9]*|s3|ec2|2fa|3d|2d|1st|2nd|3rd|` +
	`int63n?|uint32n|float32|k[0-9]+s|tls1[0-3]|ipv[46]|x25519` +
	`)$`)

// oldServerComment matches comments that tell the history of the former Node/TypeScript server.
var oldServerComment = regexp.MustCompile(`(?i)server/[\w./-]*\.ts\b|\bNode server\b|\bTypeScript server\b|\bTS server\b|\bthe TS\b|\bport of\b|\bported from server\b`)

// typographic are the characters that do not belong in a comment: guillemets and curly quotes.
const typographic = "«»‘’“”‚„"

func runHumanNames(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		filename := pass.Fset.Position(f.Pos()).Filename
		if skipHuman(filename, f) {
			continue
		}
		checkHumanFile(pass, f, filename)
	}
	return nil, nil
}

// skipHuman reports whether the file is generated output.
func skipHuman(filename string, f *ast.File) bool {
	slash := strings.ReplaceAll(filename, "\\", "/")
	if strings.HasSuffix(slash, "_sqlc.go") || strings.Contains(slash, "/internal/platform/db/jet/") {
		return true
	}
	return ast.IsGenerated(f)
}

func checkHumanFile(pass *analysis.Pass, f *ast.File, filename string) {
	if seg, bad := codeSegmentOfFile(path.Base(filename)); bad {
		pass.Reportf(f.Name.Pos(), "file name %q has the taxonomy code %q: name the file by concept", path.Base(filename), seg)
	}
	checkNames(pass, f)
	checkComments(pass, f)
	checkRawChars(pass, f, filename)
}

// splitName splits an identifier into its words: on underscores and on lower-to-upper case changes. Digits stay with
// the word before them, so sha256 and s4 are one word each.
func splitName(name string) []string {
	var words []string
	for part := range strings.SplitSeq(name, "_") {
		runes := []rune(part)
		start := 0
		for i := 1; i < len(runes); i++ {
			prev, cur := runes[i-1], runes[i]
			lowerToUpper := (unicode.IsLower(prev) || unicode.IsDigit(prev)) && unicode.IsUpper(cur)
			acronymEnd := unicode.IsUpper(prev) && unicode.IsUpper(cur) && i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if lowerToUpper || acronymEnd {
				words = append(words, string(runes[start:i]))
				start = i
			}
		}
		if start < len(runes) {
			words = append(words, string(runes[start:]))
		}
	}
	return words
}

// codeSegment returns the first word of name that is a taxonomy code.
func codeSegment(name string) (string, bool) {
	for _, w := range splitName(name) {
		if isCodeWord(w) {
			return w, true
		}
	}
	return "", false
}

func isCodeWord(w string) bool {
	if !codeToken.MatchString(w) {
		return false
	}
	return w != "s3" // the AWS service
}

// codeSegmentOfFile looks for a code in the words of a file name; the extensions and the _test suffix are dropped.
func codeSegmentOfFile(base string) (string, bool) {
	name := base
	if i := strings.Index(name, "."); i >= 0 {
		name = name[:i]
	}
	for part := range strings.SplitSeq(name, "_") {
		if isCodeWord(part) {
			return part, true
		}
	}
	return "", false
}

// realTerm reports whether the digits at the end of name belong to a real term.
func realTerm(name string) bool {
	words := splitName(name)
	if len(words) == 0 {
		return false
	}
	return realTerms.MatchString(strings.ToLower(words[len(words)-1]))
}

type declaredName struct {
	ident *ast.Ident
	name  string
}

// checkNames reports code segments and numbered variants among the names the file declares.
func checkNames(pass *analysis.Pass, f *ast.File) {
	var decls []declaredName
	names := map[string]bool{}
	for id, obj := range pass.TypesInfo.Defs {
		if obj == nil || id.Name == "_" || pass.Fset.File(id.Pos()) != pass.Fset.File(f.Pos()) {
			continue
		}
		decls = append(decls, declaredName{id, id.Name})
		names[id.Name] = true
	}
	sort.Slice(decls, func(i, j int) bool { return decls[i].ident.Pos() < decls[j].ident.Pos() })
	for _, d := range decls {
		if seg, ok := codeSegment(d.name); ok {
			pass.Reportf(d.ident.Pos(), "name %q has the taxonomy code %q: name the concept", d.name, seg)
			continue
		}
		m := digitSuffix.FindStringSubmatch(d.name)
		if m == nil || realTerm(d.name) || strings.HasSuffix(m[1], "_") {
			continue
		}
		if names[m[1]] {
			pass.Reportf(d.ident.Pos(), "name %q is a numbered variant of %q: give each a name that says what differs", d.name, m[1])
		}
	}
}

// checkComments reports comments about the old server and typographic quotes in comments.
func checkComments(pass *analysis.Pass, f *ast.File) {
	for _, group := range f.Comments {
		for _, c := range group.List {
			if m := oldServerComment.FindString(c.Text); m != "" {
				pass.Reportf(c.Pos(), "comment refers to the old server (%q): keep the compatibility fact, drop the history", m)
			}
			if i := strings.IndexAny(c.Text, typographic); i >= 0 {
				r, _ := utf8.DecodeRuneInString(c.Text[i:])
				pass.Reportf(c.Pos(), "comment has the typographic character %q: use plain quotes", r)
			}
		}
	}
}

// invisible reports whether r is a character that should be written as an escape: format controls, private use,
// the noncharacters and the byte order mark.
func invisible(r rune) bool {
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Co, r) || r == 0xFFFE || r == 0xFFFF || r == 0xFEFF ||
		(r >= 0xFDD0 && r <= 0xFDEF) || r == 0x2028 || r == 0x2029
}

// checkRawChars reports invisible characters written raw in the source, in comments and literals alike.
func checkRawChars(pass *analysis.Pass, f *ast.File, filename string) {
	src, err := pass.ReadFile(filename)
	if err != nil {
		return
	}
	tf := pass.Fset.File(f.Pos())
	for off, r := range string(src) {
		if invisible(r) {
			pass.Report(analysis.Diagnostic{
				Pos:     tf.Pos(off),
				Message: fmt.Sprintf("raw invisible character U+%04X in the source: write it as an escape (and a named constant)", r),
			})
		}
	}
}
