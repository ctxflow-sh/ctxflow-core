package cli

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
)

// source is where a token came from.
type source string

const (
	sourceFlag        source = "flag"
	sourceEnvironment source = "environment"
	sourceKeyring     source = "keyring"
	sourceFile        source = "file"
	// sourceStdin and sourceBrowser are the sources of a token that login has not stored yet.
	sourceStdin   source = "stdin"
	sourceBrowser source = "browser"
)

// credential is the token of a request and where it came from.
type credential struct {
	token  string
	source source
	// path is the file of the token when the source is the file.
	path string
	// session is set for a stored browser login, whose token is renewed.
	session *session
}

// from is where the token came from, in words.
func (c credential) from() string {
	switch c.source {
	case sourceFlag:
		return "--" + flagToken
	case sourceEnvironment:
		return accessVar
	case sourceKeyring:
		return "the system keyring"
	case sourceFile:
		return c.path
	case sourceStdin:
		return "the standard input"
	case sourceBrowser:
		return "the browser login"
	}
	return string(c.source)
}

// again is the command that stores another credential in place of this one, empty for one that was not stored. login
// writes the login command of the server.
func (c credential) again(login func(...string) string) string {
	switch {
	case c.session != nil:
		return login()
	case c.source == sourceKeyring || c.source == sourceFile:
		return login("--" + flagWithToken)
	}
	return ""
}

// loginCommand is the login to suggest for base. It names base when a command without --api-url would go to another
// server, so that no credential is sent there.
func (p Program) loginCommand(base string, flags ...string) string {
	words := append([]string{"ctxflow", cmdLogin}, flags...)
	named := p.Getenv(apiURLVar)
	if named == "" {
		// A store that cannot be read names no server: base is then named unless it is the default one.
		named, _ = lastLogin()
	}
	if bare, err := parseBaseURL(cmp.Or(named, defaultAPIURL)); err != nil || bare != base {
		words = append(words, "--"+flagAPIURL, base)
	}
	return strings.Join(words, " ")
}

// address is the server a command goes to: --api-url, then CTXFLOW_API_URL, then the server of the last login, then
// the default one, which isDefault reports. The store is not read when the first two name one.
func (p Program) address(cmd *cobra.Command) (base string, isDefault bool, err error) {
	flag, err := cmd.Flags().GetString(flagAPIURL)
	if err != nil {
		return "", false, err
	}
	named := cmp.Or(flag, p.Getenv(apiURLVar))
	if named == "" {
		if named, err = lastLogin(); err != nil && !p.storeOptional {
			return "", false, err
		}
	}
	base, err = parseBaseURL(cmp.Or(named, defaultAPIURL))
	return base, named == "", err
}

// lastLogin is the server of the last login, empty when there is none. A user with no configuration directory has
// none, which is not an error: the command may need no stored credential.
func lastLogin() (string, error) {
	files, err := openStore()
	if err != nil {
		return "", nil
	}
	file, err := files.load()
	return file.Current, err
}

// credential is the token of a request to base: --token, then CTXFLOW_TOKEN, then the one stored for base. The store
// is read only when the first two give none.
func (p Program) credential(cmd *cobra.Command, base string) (credential, error) {
	flag, err := cmd.Flags().GetString(flagToken)
	if err != nil {
		return credential{}, err
	}
	found := credential{token: strings.TrimSpace(flag), source: sourceFlag}
	if found.token == "" {
		found = credential{token: strings.TrimSpace(p.Getenv(accessVar)), source: sourceEnvironment}
	}
	if found.token == "" {
		if found, err = p.storedCredential(base); err != nil {
			return credential{}, err
		}
	}
	return found, checkToken(found.token)
}

// storedCredential is the credential stored for base, and only for it.
func (p Program) storedCredential(base string) (credential, error) {
	none := &failure{status: exitCredential, message: fmt.Sprintf(
		"this command needs a token, and there is none stored for %s: run \"%s\" (or \"%s\"), pass --%s or set %s",
		base, p.loginCommand(base), p.loginCommand(base, "--"+flagWithToken), flagToken, accessVar)}
	files, err := openStore()
	if err != nil {
		return credential{}, none
	}
	file, err := files.load()
	if err != nil {
		return credential{}, err
	}
	stored, found := file.Servers[base]
	if !found {
		return credential{}, none
	}
	if stored.Storage == "" {
		return credential{}, sessionEnded(base, p.loginCommand(base))
	}
	out := credential{source: sourceFile, path: files.path()}
	if stored.Storage == inKeyring {
		out.source = sourceKeyring
	}
	kept, err := files.read(base, stored)
	if err != nil {
		var flags []string
		if stored.Kind != kindOAuth {
			flags = []string{"--" + flagWithToken}
		}
		return credential{}, &failure{status: exitCredential, message: fmt.Sprintf(
			"cannot use the token of %s stored in %s: %v\n  Run \"%s\" again.",
			base, out.from(), err, p.loginCommand(base, flags...))}
	}
	p.hideSecret(kept)
	out.token = kept.bearer()
	if stored.Kind == kindOAuth {
		out.session = &session{program: p, files: files, kept: kept, interrupted: stored.RenewingSince != nil}
	}
	return out, nil
}

// hideSecret keeps the values of a secret out of the error output.
func (p Program) hideSecret(kept secret) {
	p.secrets.hide(kept.Token)
	p.secrets.hide(kept.Access)
	p.secrets.hide(kept.Refresh)
}

// checkToken refuses a token that cannot be sent in a header. The error does not repeat it.
func checkToken(token string) error {
	if strings.ContainsFunc(token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return errors.New("the token has white space or a control character inside")
	}
	return nil
}
