package cmd

import (
	"io"
	"os"

	"github.com/spf13/cobra"
)

const (
	evalFileFlag          = "file"
	stdinMarker           = "-"
	inputSourceSuggestion = "pass code as an argument, use - to read from stdin, or use --file FILE"
)

var evalCmd = &cobra.Command{
	Use:   "eval [code]",
	Short: "Evaluate one snippet (expression, statements, or declarations) and print the result envelope",
	Args:  cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		input, ok := resolveInput(cmd, args)
		if !ok {
			return
		}
		eng, _, err := newEngine(cmd)
		if err != nil {
			failUsage(cmd, err.Error(), "")
			return
		}
		printOutcome(eng.Eval(nil, input))
	},
}

func init() {
	addEvaluationFlags(evalCmd)
}

func addEvaluationFlags(command *cobra.Command) {
	addOutputLimit(command)
	command.Flags().StringP(evalFileFlag, "f", "", "read the snippet from a file")
}

// resolveInput reads the single input source selected by the evaluation command.
func resolveInput(cmd *cobra.Command, args []string) (string, bool) {
	file := cmd.Flags().Lookup(evalFileFlag)
	var data []byte
	var err error
	switch {
	case file.Changed && len(args) > 0:
		failUsage(cmd, "specify only one input source", inputSourceSuggestion)
		return "", false
	case file.Changed:
		path := file.Value.String()
		if path == "" {
			failUsage(cmd, "--file requires a non-empty path", "")
			return "", false
		}
		data, err = os.ReadFile(path)
	case len(args) == 0:
		failUsage(cmd, "no code given", inputSourceSuggestion)
		return "", false
	case args[0] == stdinMarker:
		data, err = io.ReadAll(cmd.InOrStdin())
	default:
		return args[0], true
	}
	if err != nil {
		failUsage(cmd, err.Error(), "")
		return "", false
	}
	return string(data), true
}
