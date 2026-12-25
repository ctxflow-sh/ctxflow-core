package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

// versionCommand is "version".
func (p Program) versionCommand() *cobra.Command {
	return &cobra.Command{
		Use: cmdVersion, Short: "Print the version", Args: noArguments,
		RunE: func(cmd *cobra.Command, _ []string) error { return p.printVersion(cmd) },
	}
}

// printVersion writes the version of the program, for "version" and --version. It needs no server and no credential.
func (p Program) printVersion(cmd *cobra.Command) error {
	asJSON, err := cmd.Flags().GetBool(flagJSON)
	if err != nil {
		return err
	}
	out := output{out: cmd.OutOrStdout(), json: asJSON}
	if !asJSON {
		return out.write([]byte("ctxflow " + p.Version + "\n"))
	}
	body, err := json.Marshal(struct {
		Version string `json:"version"`
	}{p.Version})
	if err != nil {
		return &failure{status: exitFailed, message: fmt.Sprintf("write the answer: %v", err)}
	}
	return out.writeJSON(body)
}

// rootCommand is what the program does when no command is named: --version, or say that a command is missing.
func (p Program) rootCommand(cmd *cobra.Command, args []string) error {
	asked, err := cmd.Flags().GetBool(flagVersion)
	if err != nil {
		return err
	}
	if asked && len(args) == 0 {
		return p.printVersion(cmd)
	}
	return missingCommand(cmd, args)
}
