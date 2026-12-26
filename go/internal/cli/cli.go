// Package cli is the command line of the public API: one command per operation of the public OpenAPI document, built
// when the program starts, so a new operation needs no code here.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

const (
	flagToken   = "token"
	flagAPIURL  = "api-url"
	flagJSON    = "json"
	flagData    = "data"
	flagTimeout = "timeout"
	flagNoRetry = "no-retry"
	flagAll     = "all"
	flagYes     = "yes"
	flagVersion = "version"

	// accessVar and apiURLVar are the variables of the client. The ingest key of the SDKs and the base URL of the server
	// have their own and are never read here.
	accessVar     = "CTXFLOW_TOKEN"
	apiURLVar     = "CTXFLOW_API_URL"
	defaultAPIURL = "https://app.ctxflow.sh"
	// ciVar is how CI services say that a program runs in them.
	ciVar = "CI"

	cmdHelp       = "help"
	cmdCompletion = "completion"
	cmdVersion    = "version"
)

// Program is what the command line runs in.
type Program struct {
	Version string
	// Usage is the help of the commands that are not API commands, and Reserved their names.
	Usage    string
	Reserved []string

	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Getenv         func(string) string

	// secrets hides values from Stderr, and interactive says that there is a person to ask; Run sets both.
	secrets     *redacting
	interactive bool
	// storeOptional is set to name a server even when the credentials file cannot be read: it then names none.
	storeOptional bool
}

// Run runs args, the arguments of the program, as an API command (or one of the client: an account command, help,
// completion or version) and returns the exit status (see exitHelp).
func Run(ctx context.Context, p Program, args []string) int {
	p.interactive = isTerminal(p.Stdin) && isTerminal(p.Stderr)
	// Every message of the error output is cleaned before the tokens are looked for in it.
	p.secrets = redact(p.Stderr, args, p.Getenv(accessVar))
	p.Stderr = cleaning{p.secrets}
	own := []string{cmdHelp, cmdCompletion, cmdVersion, cmdLogin, cmdLogout, cmdWhoami}
	basePath, endpoints, err := load(publicDocument, append(own, p.Reserved...))
	if err != nil {
		err = &failure{status: exitFailed, message: "the API commands cannot be built: " + err.Error()}
		return p.report(err, nil, wantsJSON(args))
	}
	root := p.root(basePath, endpoints)
	root.SetArgs(args)
	if len(args) == 0 {
		root.SetOut(p.Stderr)
		_ = root.Help()
		return exitUsage
	}
	// Looked for before the flags are parsed: those of a mistyped command would be reported instead of it.
	if group, word, ok := mistyped(root, args); ok {
		return p.report(unknownCommand(group, word), group, wantsJSON(args))
	}
	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return exitOK
	}
	return p.report(err, cmd, wantsJSON(args))
}

// report prints the error of a command and returns its exit status.
func (p Program) report(err error, cmd *cobra.Command, asJSON bool) int {
	_, _ = fmt.Fprintf(p.Stderr, "Error: %s\n", err)
	status := exitUsage
	if f, ok := errors.AsType[*failure](err); ok {
		status = f.status
	} else {
		_, _ = fmt.Fprintf(p.Stderr, "Run \"%s --help\" for usage.\n", cmd.CommandPath())
	}
	if asJSON {
		_, _ = fmt.Fprintf(p.Stderr, "%s\n", errorLine(err))
	}
	return status
}

// wantsJSON reads --json from the text of the command line: the flag parser stops at a wrong argument, which can be
// before it. As for the parser, the last one counts.
func wantsJSON(args []string) bool {
	on := false
	for _, a := range args {
		name, value, valued := strings.Cut(a, "=")
		switch {
		case a == "--":
			return on
		case name != "--"+flagJSON:
		case !valued:
			on = true
		default:
			parsed, err := strconv.ParseBool(value)
			on = err == nil && parsed
		}
	}
	return on
}

// root builds the command tree: a command per group, one per endpoint under it, those of the account, help,
// completion and version.
func (p Program) root(basePath string, endpoints []endpoint) *cobra.Command {
	root := &cobra.Command{
		Use: "ctxflow", SilenceErrors: true, SilenceUsage: true,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		Args:              cobra.ArbitraryArgs,
		RunE:              p.rootCommand,
	}
	// Of the program only, so that a flag of an API command can have the same name.
	root.Flags().Bool(flagVersion, false, "print the version")
	root.SetIn(p.Stdin)
	root.SetOut(p.Stdout)
	root.SetErr(p.Stderr)
	flags := root.PersistentFlags()
	flags.String(flagToken, "", "access token (default: $"+accessVar+", then the stored one)")
	flags.String(flagAPIURL, "",
		"URL of the server (default: $"+apiURLVar+", then the server of the last login, then "+defaultAPIURL+")")
	flags.Duration(flagTimeout, defaultTimeout,
		"longest time each try of a request may take, such as 30s or 5m; 0 is no limit; a try that runs out of it is not repeated")
	flags.Bool(flagJSON, false, "print the answer as JSON")
	flags.Bool(flagNoRetry, false,
		"do not try a failed request again (a 502, 503 or 504 with an API error other than UNAVAILABLE never is)")

	groups := map[string]*cobra.Command{}
	for _, e := range endpoints {
		group := groups[e.group]
		if group == nil {
			group = &cobra.Command{Use: e.group, Short: "Commands of " + e.tag, Args: cobra.ArbitraryArgs, RunE: missingCommand}
			groups[e.group] = group
			root.AddCommand(group)
		}
		group.AddCommand(p.command(basePath, e))
	}
	root.AddCommand(p.accountCommands(basePath)...)
	root.AddCommand(completionCommand(root), p.versionCommand())
	root.SetHelpCommand(helpCommand(root))
	// Added now and not when cobra runs, so that it is already a command when a mistyped one is looked for.
	root.InitDefaultHelpCmd()

	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd != root {
			defaultHelp(cmd, args)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "\n\"ctxflow %s\" lists the exit statuses.\n", cmdHelp)
			return
		}
		_, _ = fmt.Fprint(cmd.OutOrStdout(), p.overview(endpoints))
	})
	return root
}

// noArguments refuses positional arguments without repeating them: one could be a misplaced token.
func noArguments(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return errors.New("unexpected argument: every input is a flag (write a boolean one as --flag=false)")
	}
	return nil
}

// commandFlags are the values of the flags of one command.
type commandFlags struct {
	inputs   []*input
	all, yes bool
	data     string
}

// addFlags gives the command a flag per input of the endpoint, and those its kind of operation takes.
func addFlags(cmd *cobra.Command, e endpoint) *commandFlags {
	flags := &commandFlags{inputs: make([]*input, len(e.fields))}
	for i, f := range e.fields {
		flags.inputs[i] = &input{field: f}
		flag := cmd.Flags().VarPF(flags.inputs[i], f.flag, "", f.usage())
		if f.kind == kindBool {
			flag.NoOptDefVal = "true"
		}
	}
	if paged(e.queries()) {
		cmd.Flags().BoolVar(&flags.all, flagAll, false, "get every page and give them as one answer")
	}
	if e.body != nil {
		cmd.Flags().StringVar(&flags.data, flagData, "", "the whole body: JSON, @file, or - for the standard input; body flags override its fields")
	}
	if e.destructive {
		cmd.Flags().BoolVar(&flags.yes, flagYes, false, "do not ask for confirmation")
	}
	return flags
}

// command is the command of an endpoint: a flag per input, and the request when it runs.
func (p Program) command(basePath string, e endpoint) *cobra.Command {
	long := e.summary
	if e.description != "" {
		long += "\n\n" + e.description
	}
	cmd := &cobra.Command{Use: e.name, Short: e.summary, Long: long, Args: noArguments}
	flags := addFlags(cmd, e)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		var given *string
		if cmd.Flags().Changed(flagData) {
			given = &flags.data
		}
		request, err := newCall(e, flags.inputs, given, cmd.InOrStdin())
		if err != nil {
			return err
		}
		to, err := p.server(cmd, basePath, e.needsToken)
		if err != nil {
			return err
		}
		if e.destructive && !flags.yes {
			if err := p.confirm(cmd, question(e, flags.inputs, given, to.base)); err != nil {
				return err
			}
		}
		out, err := commandOutput(cmd)
		if err != nil {
			return err
		}
		return out.run(cmd.Context(), to, request, flags.all)
	}
	return cmd
}

// commandOutput is where a command writes, in the form that --json asks for.
func commandOutput(cmd *cobra.Command) (output, error) {
	asJSON, err := cmd.Flags().GetBool(flagJSON)
	return output{out: cmd.OutOrStdout(), notices: cmd.ErrOrStderr(), json: asJSON}, err
}

// refuseEmpty fails for a flag given with no value: most likely a variable of a script that is not set, and another
// token or server must not be used instead.
func refuseEmpty(cmd *cobra.Command, names ...string) error {
	for _, name := range names {
		value, err := cmd.Flags().GetString(name)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed(name) && strings.TrimSpace(value) == "" {
			return errors.New("--" + name + " is empty")
		}
	}
	return nil
}

// server reads where to send a request and with what token; an operation that needs none gets none.
func (p Program) server(cmd *cobra.Command, basePath string, needsToken bool) (server, error) {
	if err := refuseEmpty(cmd, flagToken, flagAPIURL); err != nil {
		return server{}, err
	}
	timeout, err := cmd.Flags().GetDuration(flagTimeout)
	if err != nil {
		return server{}, err
	}
	if timeout < 0 {
		return server{}, errors.New("--" + flagTimeout + " cannot be negative")
	}
	noRetry, err := cmd.Flags().GetBool(flagNoRetry)
	if err != nil {
		return server{}, err
	}
	base, isDefault, err := p.address(cmd)
	if err != nil {
		return server{}, err
	}
	to := server{
		base: base, isDefault: isDefault, url: base + basePath, timeout: timeout, userAgent: "ctxflow-cli/" + p.Version,
		noRetry: noRetry, notices: p.Stderr, client: newClient(),
		login: func(flags ...string) string { return p.loginCommand(base, flags...) },
	}
	if !needsToken {
		return to, nil
	}
	found, err := p.credential(cmd, base)
	if err != nil {
		return server{}, err
	}
	if found.session != nil {
		found.session.via = to
	}
	to.credential = found
	return to, nil
}

// redacting hides secrets from what is written to the error output.
type redacting struct {
	out io.Writer
	// pairs are the values to hide, each followed by what is written instead, and secrets replaces them.
	pairs   []string
	secrets *strings.Replacer
}

// tokenShape is the shape of the tokens and keys of the API: a key, or a signed or encrypted JSON web token.
var tokenShape = regexp.MustCompile(`ctx[sp]?_[A-Za-z0-9_-]+|eyJ[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]*){2,4}`)

// redact hides, in what is written to out, anything shaped like a token and the values given as a token: a message
// must not print one, whether it comes from the flag parser or from a server.
func redact(out io.Writer, args []string, fromEnv string) *redacting {
	r := &redacting{out: out, secrets: strings.NewReplacer()}
	r.hide(fromEnv)
	for i, a := range args {
		if value, ok := strings.CutPrefix(a, "--"+flagToken+"="); ok {
			r.hide(value)
		} else if a == "--"+flagToken && i+1 < len(args) {
			r.hide(args[i+1])
		}
	}
	return r
}

// hide adds a value to hide from what is written from now on. One too short to be a secret is left.
func (r *redacting) hide(value string) {
	if value = strings.TrimSpace(value); len(value) >= 8 {
		r.pairs = append(r.pairs, value, "[token]")
		r.secrets = strings.NewReplacer(r.pairs...)
	}
}

// scrub is text without the secrets.
func (r *redacting) scrub(text string) string {
	return tokenShape.ReplaceAllString(r.secrets.Replace(text), "[token]")
}

func (r *redacting) Write(p []byte) (int, error) {
	if _, err := io.WriteString(r.out, r.scrub(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}
