package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// maxData is how much of --data the question shows.
const maxData = 60

// isTerminal is true for a file that is a terminal; a character device such as /dev/null is not one.
func isTerminal(stream any) bool {
	file, ok := stream.(interface{ Fd() uintptr })
	return ok && term.IsTerminal(int(file.Fd()))
}

// confirm asks the person at the terminal whether to send a destructive request; only "y" or "yes" says so.
func (p Program) confirm(cmd *cobra.Command, text string) error {
	if !p.interactive {
		return errors.New("this command needs --" + flagYes + " when there is no terminal to ask on")
	}
	if _, err := fmt.Fprint(cmd.ErrOrStderr(), text); err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("ask for confirmation: %v", err)}
	}
	answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil {
		// The input ended with the cursor still after the question.
		_, _ = fmt.Fprintln(cmd.ErrOrStderr())
	} else if answer = strings.TrimSpace(answer); strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes") {
		return nil
	}
	return &failure{status: exitFailed, message: "Cancelled: nothing was sent."}
}

// question is what confirm asks: what the command does, on which server, and the inputs it was given.
func question(e endpoint, inputs []*input, data *string, base string) string {
	var given []string
	secret := false
	for _, in := range inputs {
		secret = secret || in.field.writeOnly
		if in.given {
			given = append(given, in.shown()...)
		}
	}
	if data != nil {
		given = append(given, "--"+flagData+" "+shownData(*data, secret))
	}
	text := fmt.Sprintf("%s, on %s\n", e.summary, base)
	if len(given) > 0 {
		text += indent + strings.Join(given, " ") + "\n"
	}
	return text + "Continue? [y/N] "
}

// shown is the flag of a given input as it could be typed; the value of a secret one is never in it.
func (in *input) shown() []string {
	f := in.field
	values := slices.Clone(in.texts)
	switch {
	case f.writeOnly:
		values = []string{fromStdin}
	case f.in == inBody:
		var text string
		if json.Unmarshal(in.raw, &text) != nil || string(in.raw) == "null" {
			text = string(in.raw)
		}
		values = []string{text}
	}
	separator := " "
	if f.kind == kindBool {
		separator = "="
	}
	for i, value := range values {
		values[i] = "--" + f.flag + separator + shellWord(oneLine(value))
	}
	return values
}

// shownData is the value of --data as the question shows it: cut when long, and not at all when it may hold a secret.
func shownData(data string, secret bool) string {
	if secret && data != fromStdin && !strings.HasPrefix(data, "@") {
		return "(not shown)"
	}
	return shellWord(cut(oneLine(data), maxData))
}
