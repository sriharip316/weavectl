package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/sriharip316/weavectl/internal/config"
	"github.com/sriharip316/weavectl/internal/printer"
)

// newConfigCommand views and changes the config file that --config selects
// and --no-config opts out of entirely.
func newConfigCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "View or modify the config file (see subcommands)",
	}
	cmd.AddCommand(newConfigGetContextsCommand(), newConfigUseContextCommand())
	return cmd
}

// config get-contexts [NAME]: the contexts in the config file, the default
// one marked. API keys are never printed.
func newConfigGetContextsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get-contexts [NAME]",
		Short: "List the contexts in the config file",
		Long: `List the contexts in the config file, marking the default one (the
context current-context names) with *. NAME narrows the result to a
single context. API keys are never printed.`,
		Args: cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := printer.ParseFormat(outputFlag(cmd))
			if err != nil {
				return err
			}
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			contexts, err := config.ListContexts(configOptions(cmd), name)
			if err != nil {
				return err
			}
			items := make([]any, len(contexts))
			rows := make([][]string, len(contexts))
			for i, c := range contexts {
				items[i] = c
				rows[i] = contextRow(c)
			}
			return printObjects(cmd.OutOrStdout(), format, name != "", items, contextHeaders, rows...)
		},
	}
	cmd.Flags().StringP("output", "o", "table", "output format: table, json or yaml")
	return cmd
}

// config use-context NAME: makes NAME the default context. --context
// overrides the default for one invocation; this changes it for every
// later one.
func newConfigUseContextCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "use-context NAME",
		Short: "Set the default context in the config file",
		Long: `Sets current-context in the config file to NAME, so later commands
use that context unless --context, --server/--api-key or
WEAVECTL_SERVER/WEAVECTL_API_KEY override the connection for a single
invocation. The context must already exist: contexts are created by
editing the config file.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := config.SetCurrentContext(configOptions(cmd), args[0]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "context %q set as default\n", args[0])
			return nil
		},
	}
}

var contextHeaders = []string{"CURRENT", "NAME", "SERVER"}

func contextRow(c config.ContextInfo) []string {
	current := " "
	if c.Current {
		current = "*"
	}
	return []string{current, c.Name, c.Server}
}
