package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/ensoria/replai/internal/engine"
	"github.com/ensoria/replai/internal/envelope"
	"github.com/ensoria/replai/internal/project"
	"github.com/ensoria/replai/internal/session"
)

// Defaults per spec.
const (
	defaultTimeout   = 30 * time.Second
	defaultDepth     = 5
	defaultMaxItems  = 50
	defaultMaxStr    = 2000
	defaultMaxOutput = 16384
	defaultMaxMem    = "512MiB"
	maxOutputFlag    = "max-output"
)

var (
	flagTimeout  time.Duration
	flagDepth    int
	flagMaxItems int
	flagMaxStr   int
	flagMaxMem   string
	flagRestrict bool
	flagJSON     bool
)

// exitCode is set by command runners and returned from Execute.
var exitCode = engine.ExitOK

var rootCmd = &cobra.Command{
	Use:           "replai",
	Short:         "AI-agent-optimized Go REPL: evaluates Go code against the current project and prints exactly one JSON object per invocation",
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	if command, err := rootCmd.ExecuteC(); err != nil {
		printEnvelope(envelope.NewError(envelope.KindInternal, err.Error()), outputLimit(command))
		return engine.ExitUsage
	}
	return exitCode
}

func init() {
	pf := rootCmd.PersistentFlags()
	pf.DurationVar(&flagTimeout, "timeout", defaultTimeout, "kill the evaluation after this duration (exit code 124)")
	pf.IntVar(&flagDepth, "depth", defaultDepth, "max nesting depth expanded in value repr")
	pf.IntVar(&flagMaxItems, "max-items", defaultMaxItems, "max slice/map items shown in value repr")
	pf.IntVar(&flagMaxStr, "max-str", defaultMaxStr, "max string length shown in value repr")
	pf.StringVar(&flagMaxMem, "max-mem", defaultMaxMem, "GOMEMLIMIT for the evaluation process (best effort)")
	pf.BoolVar(&flagRestrict, "restrict", false, "reject snippets importing os, os/exec, net, syscall (static check)")
	pf.BoolVar(&flagJSON, "json", false, "with --help: print command help as JSON")

	rootCmd.SetHelpFunc(func(c *cobra.Command, args []string) {
		if flagJSON {
			printHelpJSON(c)
			return
		}
		printHelpJSON(c)
	})

	rootCmd.AddCommand(evalCmd, sessionCmd, versionCmd)
}

func addOutputLimit(command *cobra.Command) {
	command.Flags().Int(maxOutputFlag, defaultMaxOutput,
		fmt.Sprintf("limit the JSON body to this many bytes (0 or at least %d)", envelope.MinOutputBytes))
	command.PreRunE = func(cmd *cobra.Command, _ []string) error {
		limit, err := cmd.Flags().GetInt(maxOutputFlag)
		if err != nil {
			return err
		}
		if limit != 0 && limit < envelope.MinOutputBytes {
			return fmt.Errorf("--%s must be 0 or at least %d bytes", maxOutputFlag, envelope.MinOutputBytes)
		}
		return nil
	}
}

// outputLimit leaves commands without the flag and invalid flag diagnostics uncapped.
func outputLimit(command *cobra.Command) int {
	if command == nil {
		return 0
	}
	limit, err := command.Flags().GetInt(maxOutputFlag)
	if err != nil || limit < envelope.MinOutputBytes {
		return 0
	}
	return limit
}

func engineOptions(command *cobra.Command) *engine.Options {
	return &engine.Options{
		Timeout:   flagTimeout,
		Depth:     flagDepth,
		MaxItems:  flagMaxItems,
		MaxStr:    flagMaxStr,
		MaxOutput: outputLimit(command),
		MaxMem:    flagMaxMem,
		Restrict:  flagRestrict,
	}
}

// newEngine locates the project from the working directory and prepares the
// .replai layout.
func newEngine(command *cobra.Command) (*engine.Engine, *project.Project, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, nil, err
	}
	p, err := project.Find(cwd)
	if err != nil {
		return nil, nil, err
	}
	if err := p.EnsureLayout(); err != nil {
		return nil, nil, err
	}
	return engine.New(p, engineOptions(command)), p, nil
}

func sessionStore(p *project.Project) *session.Store {
	return session.NewStore(p.SessionsDir())
}

// printOutcome writes the evaluation output and records the exit code.
func printOutcome(out *engine.Outcome) {
	fmt.Fprintln(os.Stdout, string(out.Output))
	exitCode = out.ExitCode
}

// printEnvelope writes an envelope built outside the engine.
func printEnvelope(env *envelope.Envelope, limit int) {
	fmt.Fprintln(os.Stdout, string(env.Marshal(limit)))
}

// failUsage reports a replai usage error (exit code 2).
func failUsage(command *cobra.Command, message, suggestion string) {
	env := envelope.NewError(envelope.KindInternal, message)
	env.Error.Suggestion = suggestion
	printEnvelope(env, outputLimit(command))
	exitCode = engine.ExitUsage
}

// printJSON marshals any fixed-order struct to stdout.
func printJSON(v interface{}) {
	data, err := json.Marshal(v)
	if err != nil {
		printEnvelope(envelope.NewError(envelope.KindInternal, err.Error()), 0)
		exitCode = engine.ExitUsage
		return
	}
	fmt.Fprintln(os.Stdout, string(data))
}
