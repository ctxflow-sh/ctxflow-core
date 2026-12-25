package cli

import (
	"cmp"
	"encoding/json"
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
	// sourceStdin is the source of a token that login has not stored yet.
	sourceStdin source = "stdin"
)

// credential is the token of a request and where it came from.
type credential struct {
	token  string
	source source
	// path is the file of the token when the source is the file.
	path string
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
	}
	return string(c.source)
}

// stored is true for a token that was read from the store.
func (c credential) stored() bool { return c.source == sourceKeyring || c.source == sourceFile }

// address is the server a command goes to: --api-url, then CTXFLOW_API_URL, then the server of the last login, then
// the default one, which isDefault reports. The store is not read when the first two name one.
func (p Program) address(cmd *cobra.Command) (base string, isDefault bool, err error) {
	flag, err := cmd.Flags().GetString(flagAPIURL)
	if err != nil {
		return "", false, err
	}
	named := cmp.Or(flag, p.Getenv(apiURLVar))
	if named == "" {
		if named, err = lastLogin(); err != nil {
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
		if found, err = storedCredential(base); err != nil {
			return credential{}, err
		}
		p.secrets.hide(found.token)
	}
	return found, checkToken(found.token)
}

// storedCredential is the credential stored for base, and only for it.
func storedCredential(base string) (credential, error) {
	none := &failure{status: exitCredential, message: fmt.Sprintf(
		"this command needs a token, and there is none stored for %s: run \"ctxflow %s --%s\", pass --%s or set %s",
		base, cmdLogin, flagWithToken, flagToken, accessVar)}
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
	out := credential{source: sourceFile, path: files.path()}
	kept := stored.Secret
	if stored.Storage == inKeyring {
		out.source = sourceKeyring
		kept, err = keyringSecret(base)
	}
	if err == nil && (kept == nil || kept.Token == "") {
		err = errors.New("it holds no token")
	}
	if err != nil {
		return credential{}, &failure{status: exitCredential, message: fmt.Sprintf(
			"cannot use the token of %s stored in %s: %v\n  Run \"ctxflow %s --%s\" again.",
			base, out.from(), err, cmdLogin, flagWithToken)}
	}
	out.token = kept.Token
	return out, nil
}

func keyringSecret(base string) (*secret, error) {
	value, err := keyringGet(base)
	if err != nil {
		return nil, err
	}
	var kept secret
	if json.Unmarshal([]byte(value), &kept) != nil {
		return nil, errors.New("the item is not one of ctxflow")
	}
	return &kept, nil
}

// checkToken refuses a token that cannot be sent in a header. The error does not repeat it.
func checkToken(token string) error {
	if strings.ContainsFunc(token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return errors.New("the token has white space or a control character inside")
	}
	return nil
}
