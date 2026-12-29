package cli

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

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

Account commands:

  login               sign in with your browser, and store the session
  login --with-token  sign in with a token read from the standard input, and store it
  logout              remove the stored credential of a server, and end its browser session
  whoami              say who you are, on which server and with which credential

  --token <token>    access token (default: $%s, then the one stored by login)
  --api-url <url>    URL of the server (default: $%s, then the one of the last login, then %s)
  --timeout <time>   longest time each try of a request may take, such as 30s or 5m; 0 is no limit (default: %s)
  --json             print the answer as JSON
  --no-retry         do not try a failed request again

  A request that runs out of --timeout is not tried again, nor is a 502, 503 or 504 that carries an error of the API
  other than UNAVAILABLE.

  completion <shell>  print a completion script (%s)

  "ctxflow <group> --help" lists the commands of a group, "ctxflow <group> <command> --help" the flags of a command.

%s
`, accessVar, apiURLVar, defaultAPIURL, defaultTimeout, strings.Join(shells, ", "), exitHelp)
	return text.String()
}

// missingCommand is what a command that only holds others does when it is called.
func missingCommand(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return unknownCommand(cmd, args[0])
	}
	cmd.SetOut(cmd.ErrOrStderr())
	if err := cmd.Help(); err != nil {
		return err
	}
	return errors.New("a command is missing")
}

// mistyped finds a word after the program or a group that is none of its commands.
func mistyped(root *cobra.Command, args []string) (*cobra.Command, string, bool) {
	// Cobra adds the hidden commands that completion scripts call, "__complete" and the like, only when it runs.
	group, rest, _ := root.Find(args)
	if !group.HasSubCommands() || len(rest) == 0 || strings.HasPrefix(rest[0], "-") || strings.HasPrefix(rest[0], "__") {
		return nil, "", false
	}
	return group, rest[0], true
}

// unknownCommand says which word is not a command of parent and which ones are close to it. A word shaped like a token
// or a key is not repeated.
func unknownCommand(parent *cobra.Command, word string) error {
	if secretStart.MatchString(word) {
		return fmt.Errorf("unknown command for %q", parent.CommandPath())
	}
	message := fmt.Sprintf("unknown command %q for %q", word, parent.CommandPath())
	parent.SuggestionsMinimumDistance = 2
	// Every command starts with an empty word.
	if near := parent.SuggestionsFor(word); word != "" && len(near) > 0 {
		message += "\n  Did you mean: " + strings.Join(near, ", ") + "?"
	}
	return errors.New(message)
}

// secretStart is how a token or a key begins, even one that was cut short.
var secretStart = regexp.MustCompile(`ctx[sp]?_|eyJ`)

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
			if err != nil {
				return errors.New("unknown help topic")
			}
			if len(rest) > 0 {
				return unknownCommand(target, rest[0])
			}
			return target.Help()
		},
	}
}
