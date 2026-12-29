package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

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

	// stillOpen ends the warning about a session that could not be revoked.
	stillOpen = "could not be ended on the server, where it stays open for up to 30 days: " +
		"revoke it in Connected apps of the web app."

	// olderServer says why nothing names the user of a token.
	olderServer = "This server is an older version: it does not say who the token belongs to."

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
		Use: cmdLogin, Short: "Sign in and store the credential", Args: onlyStdin,
		Long: "Sign in with your browser, and store the session for that server: it is renewed by itself until you run " +
			"\"ctxflow logout\".\n\nWith --" + flagWithToken + ", read a service key or a personal token from the standard " +
			"input instead, check it against the server and store it.\n\nThe credential goes to the system keyring, or to a " +
			"file only you can read when there is no keyring.\n\nIn CI with no terminal there is nobody to approve in a browser: " +
			"use --" + flagWithToken + ", or set " + accessVar + " and do not log in.\n\nWith --" + flagJSON + ", print the server, " +
			"where the credential is stored and who it belongs to, as \"ctxflow " + cmdWhoami + " --" + flagJSON + "\" does.\n\n" +
			"  ctxflow login\n  ctxflow login --with-token < token.txt",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed(flagToken) {
				return errors.New("login takes no --" + flagToken + ": it reads a token from the standard input, with --" + flagWithToken)
			}
			return p.login(cmd, basePath, withToken, insecure)
		},
	}
	login.Flags().BoolVar(&withToken, flagWithToken, false, "read a token from the standard input, with no browser")
	login.Flags().BoolVar(&insecure, flagInsecureStorage, false, "store the credential in a file, not in the system keyring")
	logout := &cobra.Command{
		Use: cmdLogout, Short: "Remove the stored credential of a server", Args: noArguments,
		RunE: func(cmd *cobra.Command, _ []string) error { return p.logout(cmd, basePath) },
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

// login signs in with the browser, or with the token of the standard input, and stores the credential. Nothing changes
// when the server does not accept it, or in CI without a terminal, where nobody would use the browser.
func (p Program) login(cmd *cobra.Command, basePath string, withToken, insecure bool) error {
	if !withToken && !p.interactive && p.inCI() {
		return p.noBrowserInCI(cmd, basePath)
	}
	to, files, err := p.serverAndStore(cmd, basePath, "there is no place to store the credential")
	if err != nil {
		return err
	}
	// A file that cannot be used is reported before anything is asked of the server.
	if _, err := files.load(); err != nil {
		return err
	}
	out, err := commandOutput(cmd)
	if err != nil {
		return err
	}
	target := loginTarget{to: to, files: files, insecure: insecure, out: out}
	if withToken {
		return p.tokenLogin(cmd, target)
	}
	return p.browserLogin(cmd.Context(), target)
}

// inCI is true when the environment says that the program runs in CI.
func (p Program) inCI() bool {
	value := p.Getenv(ciVar)
	return value != "" && value != "false" && value != "0"
}

// noBrowserInCI is the usage error of a browser login in CI. Nothing is stored, so a place to store is not needed, and
// a credentials file that cannot be read does not stop the server from being named.
func (p Program) noBrowserInCI(cmd *cobra.Command, basePath string) error {
	p.storeOptional = true
	to, err := p.server(cmd, basePath, false)
	if err != nil {
		return err
	}
	return fmt.Errorf("login waits for an approval in a browser, and there is no terminal in CI: use \"%s\" or set %s",
		to.login("--"+flagWithToken), accessVar)
}

// serverAndStore is the server that login and logout act on, and the store of the credentials; missing is what the
// failure to have one says.
func (p Program) serverAndStore(cmd *cobra.Command, basePath, missing string) (server, store, error) {
	to, err := p.server(cmd, basePath, false)
	if err != nil {
		return server{}, store{}, err
	}
	files, err := openStore()
	if err != nil {
		return server{}, store{}, &failure{status: exitFailed, message: fmt.Sprintf("%s: %v", missing, err)}
	}
	return to, files, nil
}

// loginTarget is what a login stores a credential for, and where it says so.
type loginTarget struct {
	to       server
	files    store
	insecure bool
	// out gets the notices, and the answer when it is asked for as JSON.
	out output
}

// tokenLogin checks the token of the standard input and stores it.
func (p Program) tokenLogin(cmd *cobra.Command, target loginTarget) error {
	token, err := p.readToken(cmd.InOrStdin())
	if err != nil {
		return err
	}
	to := target.to
	to.credential = credential{token: token, source: sourceStdin}
	who, err := identify(cmd.Context(), to)
	if err != nil {
		return err
	}
	placed, err := target.files.put(cmd.Context(), to.base, kindToken, secret{Token: token}, target.insecure,
		p.retire(cmd.Context(), target))
	if err != nil {
		return err
	}
	return p.signedIn(target, who, placed)
}

// retire revokes the session of the browser login that a new login replaced.
func (p Program) retire(ctx context.Context, target loginTarget) func(entry, secret, error) {
	return func(stored entry, kept secret, unread error) {
		if unread != nil || !p.revoke(ctx, target.to, stored, kept, nil) {
			target.out.notice("Warning: the earlier session of " + target.to.base + " " + stillOpen)
		}
	}
}

// signedIn is what login says once the credential is stored.
func (p Program) signedIn(target loginTarget, who *identity, placed placement) error {
	base, notices := target.to.base, target.out
	notices.notice(greeting(base, who))
	switch {
	case placed.storage == inKeyring:
		notices.notice("Stored in the system keyring.")
	case placed.refused != nil:
		notices.notice(unencrypted(target.files, placed.refused))
	default:
		notices.notice(fmt.Sprintf("Stored unencrypted in %s (readable only by you).", target.files.path()))
	}
	warnLeftovers(notices, base, placed)
	if strings.TrimSpace(p.Getenv(accessVar)) != "" {
		notices.notice("Warning: " + accessVar + " is set and wins over the stored credential.")
	}
	if !target.out.json {
		return nil
	}
	to := target.to
	to.credential.source = source(placed.storage)
	return target.out.writeIdentity(to, who)
}

// unencrypted is the warning for a secret that the system keyring refused and that went to the file.
func unencrypted(files store, refused error) string {
	return fmt.Sprintf("Warning: no system keyring is available. The credential is stored unencrypted in %s "+
		"(readable only by you).\n  Cause: %s", files.path(), cut(oneLine(refused.Error()), maxCause))
}

// warnLeftovers says what may still be in the system keyring after a secret went elsewhere.
func warnLeftovers(notices output, server string, placed placement) {
	if errors.Is(placed.refused, errKeyringSlow) {
		notices.notice("Warning: " + mayBeHeld(server))
	}
	if placed.leftover != nil {
		notices.notice(leftoverWarning(server, placed.leftover))
	}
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

// greeting says who login signed in.
func greeting(server string, who *identity) string {
	if who == nil {
		return "Signed in to " + server + ". " + olderServer
	}
	if who.User != nil {
		return oneLine(fmt.Sprintf("Signed in as %s (%s), %s in %s.", who.User.Name, who.User.Email, who.Role, who.Organization.Name))
	}
	return oneLine(fmt.Sprintf("Signed in with the %s, %s in %s.", who.key(), who.Role, who.Organization.Name))
}

// key is the credential of the identity in words: its type, and its name when it has one.
func (who identity) key() string {
	if who.Credential.Type == string(kindOAuth) && who.Credential.Name != nil {
		return *who.Credential.Name + " (browser login)"
	}
	kind := strings.ReplaceAll(who.Credential.Type, "_", " ")
	if who.Credential.Name == nil {
		return kind
	}
	return fmt.Sprintf("%s %q", kind, *who.Credential.Name)
}

// logout removes the stored credential of the server, and ends its session when it is one of the browser login.
func (p Program) logout(cmd *cobra.Command, basePath string) error {
	to, files, err := p.serverAndStore(cmd, basePath, "find the stored credential")
	if err != nil {
		return err
	}
	open, revoked := false, false
	removed, err := files.remove(cmd.Context(), to.base, func(file saved, stored entry, kept secret, unread error) error {
		if unread != nil {
			open = true
			return nil
		}
		var failed error
		revoked = p.revoke(cmd.Context(), to, stored, kept, func() error {
			// From here the token may not work: should this command be cut off, no other one sends it.
			spent := time.Unix(0, 0).UTC()
			stored.RenewingSince = &spent
			file.Servers[to.base] = stored
			failed = files.write(file)
			return failed
		})
		open = !revoked
		return failed
	})
	if err != nil {
		return err
	}
	out, err := commandOutput(cmd)
	if err != nil {
		return err
	}
	p.signedOut(out, to.base, removed, open)
	if !out.json {
		return nil
	}
	return out.writeObject(object{{"server", to.base}, {"removed", removed.found && removed.leftover == nil}, {"revoked", revoked}})
}

// signedOut is what logout says. open is set when the session of the browser login could not be ended.
func (p Program) signedOut(notices output, base string, removed removal, open bool) {
	if !removed.found {
		notices.notice("Not signed in to " + base + ": there is nothing to remove.")
		return
	}
	notices.notice("Signed out of " + base + ".")
	if removed.kind == kindToken {
		notices.notice("The token still works on the server: revoke it on the Credentials page of the web app.")
	}
	if open {
		notices.notice("Warning: the session " + stillOpen)
	}
	if removed.leftover != nil {
		notices.notice(leftoverWarning(base, removed.leftover))
	}
	// With CTXFLOW_API_URL set, the server of the commands without a URL has not changed.
	if !removed.wasCurrent || p.Getenv(apiURLVar) != "" {
		return
	}
	notices.notice("Commands without a URL now go to " + defaultAPIURL + ".")
	if len(removed.others) > 0 {
		notices.notice("Still signed in to " + strings.Join(removed.others, ", ") + ": use --" + flagAPIURL + ".")
	}
}

// whoami says who the credential of the next command belongs to, on which server and where it came from.
func (p Program) whoami(cmd *cobra.Command, basePath string) error {
	to, err := p.server(cmd, basePath, true)
	if err != nil {
		return err
	}
	out, err := commandOutput(cmd)
	if err != nil {
		return err
	}
	who, err := identify(cmd.Context(), to)
	if err != nil {
		return err
	}
	if out.json {
		return out.writeIdentity(to, who)
	}
	if who == nil {
		out.notice(olderServer)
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
	if err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("write the answer: %v", err)}
	}
	return o.writeObject(object{{"server", to.base}, {"source", string(to.credential.source)}, {"identity", answer}})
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
