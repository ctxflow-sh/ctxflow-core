// Package cli is the command line of the public API: one command per operation of the public OpenAPI document, built
// when the program starts, so a new operation needs no code here.
package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
)

const (
	flagToken   = "token"
	flagAPIURL  = "api-url"
	flagJSON    = "json"
	flagData    = "data"
	flagTimeout = "timeout"

	// accessVar and apiURLVar are the variables of the client. The ingest key of the SDKs and the base URL of the server
	// have their own and are never read here.
	accessVar     = "CTXFLOW_TOKEN"
	apiURLVar     = "CTXFLOW_API_URL"
	defaultAPIURL = "https://app.ctxflow.sh"

	cmdHelp       = "help"
	cmdCompletion = "completion"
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
}

// Run runs args, the arguments of the program, as an API command (or help or completion) and returns the exit status:
// 0 success, 1 API or network error, 2 usage error, 3 no credential or one the server does not accept.
func Run(ctx context.Context, p Program, args []string) int {
	p.Stderr = redact(p.Stderr, args, p.Getenv(accessVar))
	basePath, endpoints, err := load(publicDocument, append([]string{cmdHelp, cmdCompletion}, p.Reserved...))
	if err != nil {
		p.printError("the API commands cannot be built: " + err.Error())
		return exitFailed
	}
	root := p.root(basePath, endpoints)
	root.SetArgs(args)
	if len(args) == 0 {
		root.SetOut(p.Stderr)
		_ = root.Help()
		return exitUsage
	}
	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return exitOK
	}
	p.printError(err.Error())
	if f, ok := errors.AsType[*failure](err); ok {
		return f.status
	}
	_, _ = fmt.Fprintf(p.Stderr, "Run \"%s --help\" for usage.\n", cmd.CommandPath())
	return exitUsage
}

func (p Program) printError(message string) {
	_, _ = fmt.Fprintf(p.Stderr, "Error: %s\n", message)
}

// root builds the command tree: a command per group, one per endpoint under it, help and completion.
func (p Program) root(basePath string, endpoints []endpoint) *cobra.Command {
	root := &cobra.Command{
		Use: "ctxflow", SilenceErrors: true, SilenceUsage: true,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		RunE:              missingCommand,
	}
	root.SetIn(p.Stdin)
	root.SetOut(p.Stdout)
	root.SetErr(p.Stderr)
	flags := root.PersistentFlags()
	flags.String(flagToken, "", "access token (default: $"+accessVar+")")
	flags.String(flagAPIURL, "", "URL of the server (default: $"+apiURLVar+", then "+defaultAPIURL+")")
	flags.Duration(flagTimeout, defaultTimeout, "longest time a request may take, such as 30s or 5m; 0 is no limit")
	flags.Bool(flagJSON, false, "print the answer as JSON (the only format today)")

	groups := map[string]*cobra.Command{}
	for _, e := range endpoints {
		group := groups[e.group]
		if group == nil {
			group = &cobra.Command{Use: e.group, Short: "Commands of " + e.tag, RunE: missingCommand}
			groups[e.group] = group
			root.AddCommand(group)
		}
		group.AddCommand(p.command(basePath, e))
	}
	root.AddCommand(completionCommand(root))
	root.SetHelpCommand(helpCommand(root))

	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd != root {
			defaultHelp(cmd, args)
			return
		}
		_, _ = fmt.Fprint(cmd.OutOrStdout(), p.overview(endpoints))
	})
	return root
}

// overview is the help of the program: the other commands, then the API groups.
func (p Program) overview(endpoints []endpoint) string {
	var names []string
	commands := map[string][]string{}
	for _, e := range endpoints {
		if commands[e.group] == nil {
			names = append(names, e.group)
		}
		commands[e.group] = append(commands[e.group], e.name)
	}
	width := len(slices.MaxFunc(append(names, ""), func(a, b string) int { return cmp.Compare(len(a), len(b)) }))
	var text strings.Builder
	fmt.Fprintf(&text, "%s\n\nAPI commands: ctxflow <group> <command> [flags]\n\n", p.Usage)
	for _, name := range names {
		fmt.Fprintf(&text, "  %-*s  %s\n", width, name, strings.Join(commands[name], ", "))
	}
	fmt.Fprintf(&text, `
  --token <token>    access token (default: $%s)
  --api-url <url>    URL of the server (default: $%s, then %s)
  --timeout <time>   longest time a request may take, such as 30s or 5m; 0 is no limit (default: %s)

  completion <shell>  print a completion script (%s)

  "ctxflow <group> --help" lists the commands of a group, "ctxflow <group> <command> --help" the flags of a command.
`, accessVar, apiURLVar, defaultAPIURL, defaultTimeout, strings.Join(shells, ", "))
	return text.String()
}

// missingCommand is what a command that only holds others does when it is called.
func missingCommand(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown command for %q", cmd.CommandPath())
	}
	cmd.SetOut(cmd.ErrOrStderr())
	if err := cmd.Help(); err != nil {
		return err
	}
	return errors.New("a command is missing")
}

// noArguments refuses positional arguments without repeating them: one could be a misplaced token.
func noArguments(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return errors.New("unexpected argument: every input is a flag (write a boolean one as --flag=false)")
	}
	return nil
}

// command is the command of an endpoint: a flag per input, and the request when it runs.
func (p Program) command(basePath string, e endpoint) *cobra.Command {
	long := e.summary
	if e.description != "" {
		long += "\n\n" + e.description
	}
	cmd := &cobra.Command{Use: e.name, Short: e.summary, Long: long, Args: noArguments}
	inputs := make([]*input, len(e.fields))
	for i, f := range e.fields {
		inputs[i] = &input{field: f}
		flag := cmd.Flags().VarPF(inputs[i], f.flag, "", f.usage())
		if f.kind == kindBool {
			flag.NoOptDefVal = "true"
		}
	}
	var data string
	if e.body != nil {
		cmd.Flags().StringVar(&data, flagData, "", "the whole body: JSON, @file, or - for the standard input; body flags override its fields")
	}
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		var given *string
		if cmd.Flags().Changed(flagData) {
			given = &data
		}
		request, err := newCall(e, inputs, given, cmd.InOrStdin())
		if err != nil {
			return err
		}
		to, err := p.server(cmd, basePath, e.needsToken)
		if err != nil {
			return err
		}
		return send(cmd.Context(), to, request, cmd.OutOrStdout())
	}
	return cmd
}

// server reads where to send a request and with what token; an operation that needs none gets none.
func (p Program) server(cmd *cobra.Command, basePath string, needsToken bool) (server, error) {
	apiURL, err := cmd.Flags().GetString(flagAPIURL)
	if err != nil {
		return server{}, err
	}
	timeout, err := cmd.Flags().GetDuration(flagTimeout)
	if err != nil {
		return server{}, err
	}
	if timeout < 0 {
		return server{}, errors.New("--" + flagTimeout + " cannot be negative")
	}
	named := cmp.Or(apiURL, p.Getenv(apiURLVar))
	base, err := parseBaseURL(cmp.Or(named, defaultAPIURL), basePath)
	if err != nil {
		return server{}, err
	}
	to := server{base: base, isDefault: named == "", url: base + basePath, timeout: timeout, userAgent: "ctxflow-cli/" + p.Version}
	if !needsToken {
		return to, nil
	}
	token, err := cmd.Flags().GetString(flagToken)
	if err != nil {
		return server{}, err
	}
	to.token = strings.TrimSpace(cmp.Or(token, p.Getenv(accessVar)))
	if to.token == "" {
		return server{}, &failure{exitCredential, "this command needs a token: pass --" + flagToken + " or set " + accessVar}
	}
	if strings.ContainsFunc(to.token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return server{}, errors.New("the token has white space or a control character inside")
	}
	return to, nil
}

var shells = []string{"bash", "zsh", "fish", "powershell"}

func completionCommand(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use: cmdCompletion + " <shell>", Short: "Print a completion script", ValidArgs: shells,
		Args: cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			switch args[0] {
			case "bash":
				return root.GenBashCompletionV2(out, true)
			case "zsh":
				return root.GenZshCompletion(out)
			case "fish":
				return root.GenFishCompletion(out, true)
			default:
				return root.GenPowerShellCompletionWithDesc(out)
			}
		},
	}
}

// helpCommand is "help [group [command]]"; an unknown name is a usage error.
func helpCommand(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use: cmdHelp + " [group] [command]", Short: "Help about a command",
		RunE: func(_ *cobra.Command, args []string) error {
			target, rest, err := root.Find(args)
			if err != nil || len(rest) > 0 {
				return errors.New("unknown help topic")
			}
			return target.Help()
		},
	}
}

// redacting hides secrets from what is written to the error output.
type redacting struct {
	out     io.Writer
	secrets *strings.Replacer
}

// tokenShape is the shape of the access tokens of the API: a key, or a signed or encrypted JSON web token.
var tokenShape = regexp.MustCompile(`ctx[sp]_[A-Za-z0-9_-]+|eyJ[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]*){2,4}`)

// redact hides, in what is written to out, anything shaped like a token and the values given as a token: a message
// must not print one, whether it comes from the flag parser or from a server.
func redact(out io.Writer, args []string, fromEnv string) io.Writer {
	values := []string{fromEnv}
	for i, a := range args {
		if value, ok := strings.CutPrefix(a, "--"+flagToken+"="); ok {
			values = append(values, value)
		} else if a == "--"+flagToken && i+1 < len(args) {
			values = append(values, args[i+1])
		}
	}
	var pairs []string
	for _, v := range values {
		if v = strings.TrimSpace(v); len(v) >= 8 {
			pairs = append(pairs, v, "[token]")
		}
	}
	return redacting{out: out, secrets: strings.NewReplacer(pairs...)}
}

func (r redacting) Write(p []byte) (int, error) {
	text := tokenShape.ReplaceAllString(r.secrets.Replace(string(p)), "[token]")
	if _, err := io.WriteString(r.out, text); err != nil {
		return 0, err
	}
	return len(p), nil
}
