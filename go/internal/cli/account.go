package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/spf13/cobra"
)

const (
	cmdLogin  = "login"
	cmdLogout = "logout"
	cmdWhoami = "whoami"

	flagWithToken       = "with-token"
	flagInsecureStorage = "insecure-storage"

	// maxCause is the most of an error of the system keyring that a warning repeats.
	maxCause = 160

	// ingestKeyPrefix starts the keys that only send data.
	ingestKeyPrefix = "ctx_"

	// The operations that say who a token belongs to, and the one that checks it on a server without the first.
	whoamiPath   = "/whoami"
	projectsPath = "/projects"
)

// accountCommands are the commands that keep the credential of the user.
func (p Program) accountCommands(basePath string) []*cobra.Command {
	var withToken, insecure bool
	login := &cobra.Command{
		Use: cmdLogin, Short: "Sign in with a token and store it", Args: onlyStdin,
		Long: "Read a service key or a personal token from the standard input, check it against the server and store it " +
			"for that server.\n\nThe token goes to the system keyring, or to a file only you can read when there is no keyring.\n\n" +
			"  ctxflow login --with-token < token.txt",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed(flagToken) {
				return errors.New("login takes no --" + flagToken + ": it reads the token from the standard input, with --" + flagWithToken)
			}
			if !withToken {
				return errors.New("login needs --" + flagWithToken + ": create a personal token on the Credentials page of the " +
					"web app and run \"ctxflow login --" + flagWithToken + " < token.txt\"")
			}
			return p.login(cmd, basePath, insecure)
		},
	}
	login.Flags().BoolVar(&withToken, flagWithToken, false, "read the token from the standard input")
	login.Flags().BoolVar(&insecure, flagInsecureStorage, false, "store the token in a file, not in the system keyring")
	logout := &cobra.Command{
		Use: cmdLogout, Short: "Remove the stored credential of a server", Args: noArguments,
		RunE: func(cmd *cobra.Command, _ []string) error { return p.logout(cmd) },
	}
	whoami := &cobra.Command{
		Use: cmdWhoami, Short: "Say who you are, on which server and with which credential", Args: noArguments,
		RunE: func(cmd *cobra.Command, _ []string) error { return p.whoami(cmd, basePath) },
	}
	return []*cobra.Command{login, logout, whoami}
}

// onlyStdin refuses the arguments of login without repeating them: one is likely the token.
func onlyStdin(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return errors.New("unexpected argument: the token is read from the standard input only")
	}
	return nil
}

// login checks the token of the standard input and stores it. Nothing changes when the server does not accept it.
func (p Program) login(cmd *cobra.Command, basePath string, insecure bool) error {
	to, err := p.server(cmd, basePath, false)
	if err != nil {
		return err
	}
	files, err := openStore()
	if err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("there is no place to store the credential: %v", err)}
	}
	// A file that cannot be used is reported before the token is asked of the server.
	if _, err := files.load(); err != nil {
		return err
	}
	token, err := p.readToken(cmd.InOrStdin())
	if err != nil {
		return err
	}
	to.credential = credential{token: token, source: sourceStdin}
	who, err := identify(cmd.Context(), to)
	if err != nil {
		return err
	}
	placed, err := files.put(cmd.Context(), to.base, token, insecure)
	if err != nil {
		return err
	}
	notices := output{notices: cmd.ErrOrStderr()}
	notices.notice(signedIn(to.base, who))
	switch {
	case placed.storage == inKeyring:
		notices.notice("Stored in the system keyring.")
	case placed.refused != nil:
		notices.notice(fmt.Sprintf("Warning: no system keyring is available. The credential is stored unencrypted in %s "+
			"(readable only by you).\n  Cause: %s", files.path(), cut(oneLine(placed.refused.Error()), maxCause)))
	default:
		notices.notice(fmt.Sprintf("Stored unencrypted in %s (readable only by you).", files.path()))
	}
	if errors.Is(placed.refused, errKeyringSlow) {
		notices.notice("Warning: " + mayBeHeld(to.base))
	}
	if placed.leftover != nil {
		notices.notice(leftoverWarning(to.base, placed.leftover))
	}
	if strings.TrimSpace(p.Getenv(accessVar)) != "" {
		notices.notice("Warning: " + accessVar + " is set and wins over the stored credential.")
	}
	return nil
}

// readToken reads the token of login, which is hidden from the error output from then on.
func (p Program) readToken(r io.Reader) (string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return "", fmt.Errorf("read the token from the standard input: %w", err)
	}
	token := strings.TrimSpace(string(data))
	p.secrets.hide(token)
	switch {
	case token == "":
		return "", errors.New("there is no token on the standard input")
	case strings.HasPrefix(token, ingestKeyPrefix):
		return "", errors.New("this is an ingest key (" + ingestKeyPrefix + "...), which only sends data: " +
			"login takes a service key or a personal token")
	}
	return token, checkToken(token)
}

func leftoverWarning(server string, err error) string {
	return fmt.Sprintf("Warning: the earlier secret is still in the system keyring (%v): remove the %s by hand.",
		err, keyringItem(server))
}

// identity is what the server says about a credential.
type identity struct {
	// raw is the answer as it came.
	raw []byte

	Credential struct {
		Type string  `json:"type"`
		Name *string `json:"name"`
	} `json:"credential"`
	User *struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"user"`
	Organization struct {
		Name string `json:"name"`
	} `json:"organization"`
	Role    string `json:"role"`
	Project *struct {
		Name string `json:"name"`
	} `json:"project"`
}

// identify asks the server who the credential of to belongs to, which also checks it. A server that does not have that
// operation only checks it, and the identity is nil.
func identify(ctx context.Context, to server) (*identity, error) {
	res, err := to.send(ctx, call{method: http.MethodGet, path: whoamiPath})
	if missingOperation(err) {
		_, err = to.send(ctx, call{method: http.MethodGet, path: projectsPath})
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	who := &identity{raw: res.body}
	if json.Unmarshal(res.body, who) != nil || who.Role == "" {
		return nil, &failure{status: exitFailed, message: fmt.Sprintf(
			"the answer of %s does not say who the token belongs to: is it the URL of a ctxflow server?", to.base)}
	}
	return who, nil
}

// missingOperation is true for the failure of a request to a route that the server does not have.
func missingOperation(err error) bool {
	f, ok := errors.AsType[*failure](err)
	return ok && f.httpStatus == http.StatusNotFound && f.envelope != nil && readEnvelope(f.envelope).unknownRoute()
}

// signedIn is what login says after the server accepted the token.
func signedIn(server string, who *identity) string {
	if who == nil {
		return "Signed in to " + server + ". This server is an older version: it does not say who the token belongs to."
	}
	if who.User != nil {
		return oneLine(fmt.Sprintf("Signed in as %s (%s), %s in %s.", who.User.Name, who.User.Email, who.Role, who.Organization.Name))
	}
	return oneLine(fmt.Sprintf("Signed in with the %s, %s in %s.", who.key(), who.Role, who.Organization.Name))
}

// key is the credential of the identity in words: its type, and its name when it has one.
func (who identity) key() string {
	kind := strings.ReplaceAll(who.Credential.Type, "_", " ")
	if who.Credential.Name == nil {
		return kind
	}
	return fmt.Sprintf("%s %q", kind, *who.Credential.Name)
}

// logout removes the stored credential of the server.
func (p Program) logout(cmd *cobra.Command) error {
	if err := refuseEmpty(cmd, flagAPIURL); err != nil {
		return err
	}
	base, _, err := p.address(cmd)
	if err != nil {
		return err
	}
	files, err := openStore()
	if err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("find the stored credential: %v", err)}
	}
	removed, err := files.remove(cmd.Context(), base)
	if err != nil {
		return err
	}
	notices := output{notices: cmd.ErrOrStderr()}
	if !removed.found {
		notices.notice("Not signed in to " + base + ": there is nothing to remove.")
		return nil
	}
	notices.notice("Signed out of " + base + ".")
	notices.notice("The token still works on the server: revoke it on the Credentials page of the web app.")
	if removed.leftover != nil {
		notices.notice(leftoverWarning(base, removed.leftover))
	}
	if removed.wasCurrent {
		notices.notice("Commands without a URL now go to " + defaultAPIURL + ".")
	}
	return nil
}

// whoami says who the credential of the next command belongs to, on which server and where it came from.
func (p Program) whoami(cmd *cobra.Command, basePath string) error {
	to, err := p.server(cmd, basePath, true)
	if err != nil {
		return err
	}
	asJSON, err := cmd.Flags().GetBool(flagJSON)
	if err != nil {
		return err
	}
	who, err := identify(cmd.Context(), to)
	if err != nil {
		return err
	}
	out := output{out: cmd.OutOrStdout(), notices: cmd.ErrOrStderr()}
	if asJSON {
		return out.writeIdentity(to, who)
	}
	if who == nil {
		out.notice("This server is an older version: it does not say who the token belongs to.")
	}
	return out.write([]byte(describe(to, who)))
}

// writeIdentity writes the JSON of whoami: the identity is the answer of the API, or null.
func (o output) writeIdentity(to server, who *identity) error {
	var answer any
	var err error
	if who != nil {
		answer, err = decodeAnswer(who.raw)
	}
	var body []byte
	if err == nil {
		body, err = encodeAnswer(object{{"server", to.base}, {"source", string(to.credential.source)}, {"identity", answer}})
	}
	if err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("write the answer: %v", err)}
	}
	return o.writeJSON(body)
}

// describe is the text of whoami, a line per fact.
func describe(to server, who *identity) string {
	var text strings.Builder
	line := func(label, value string) { fmt.Fprintf(&text, "%-12s  %s\n", label, oneLine(value)) }
	from := "from " + to.credential.from()
	if who != nil {
		if who.User != nil {
			line("User", fmt.Sprintf("%s (%s)", who.User.Name, who.User.Email))
		}
		line("Organization", who.Organization.Name)
		if who.Project != nil {
			line("Project", who.Project.Name)
		}
		line("Role", who.Role)
		from = who.key() + ", " + from
	}
	line("Server", to.base)
	line("Credential", from)
	return text.String()
}
