package cmd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/ensoria/replai/internal/engine"
)

var _ = Describe("CLI evaluation input", Ordered, ContinueOnFailure, func() {
	const (
		snippet     = "n := 40\nn + 2\n"
		snippetFile = "snippet with spaces.txt"
		missingFile = "missing snippet.txt"
	)
	var binary, root string

	BeforeAll(func(ctx SpecContext) {
		binary = buildCLITestBinary(ctx)
	}, NodeTimeout(sessionTestTimeout))

	run := func(ctx SpecContext, stdin string, exit int, args ...string) *cliTestResponse {
		GinkgoHelper()
		command := exec.CommandContext(ctx, binary, args...)
		command.Dir = root
		command.Env = append(command.Environ(), "GOWORK=off", "GOPROXY=off")
		command.Stdin = strings.NewReader(stdin)
		return waitCLI(ctx, startCLITestCommand(command), exit)
	}

	DescribeTableSubtree("using an evaluation command", func(inSession bool) {
		var args []string
		BeforeEach(func(ctx SpecContext) {
			root = GinkgoT().TempDir()
			writeWorkspaceFixture(filepath.Join(root, "go.mod"), "module example.com/eval-input\n\ngo 1.26.4\n")
			writeWorkspaceFixture(filepath.Join(root, snippetFile), snippet)
			args = []string{"eval"}
			if inSession {
				started := run(ctx, "", engine.ExitOK, "session", "start")
				Expect(started.SessionID).NotTo(BeEmpty())
				args = []string{"session", "eval", started.SessionID}
			}
		}, NodeTimeout(sessionTestTimeout))

		DescribeTable("evaluates the same multiline snippet",
			func(ctx SpecContext, inputArgs []string, stdin string) {
				out := run(ctx, stdin, engine.ExitOK, append(args, inputArgs...)...)
				Expect(out.Value).NotTo(BeNil(), string(out.Body))
				Expect(out.Value.JSON).To(MatchJSON("42"))
			},
			Entry("from the code argument", []string{snippet}, ""),
			Entry("from stdin", []string{"-"}, snippet),
			Entry("from a file using --file", []string{"--file", snippetFile}, ""),
			Entry("from a file using -f", []string{"-f", snippetFile}, ""),
		)

		DescribeTable("rejects invalid input with a single JSON usage error",
			func(ctx SpecContext, inputArgs []string, message string) {
				out := run(ctx, snippet, engine.ExitUsage, append(args, inputArgs...)...)
				Expect(out.Error).NotTo(BeNil(), string(out.Body))
				Expect(out.Error.Message).To(ContainSubstring(message))
				if inSession {
					log := run(ctx, "", engine.ExitOK, "session", "log", args[2])
					Expect(log.Log).To(BeEmpty())
				}
			},
			Entry("without an input source even if stdin has data", []string{}, "no code given"),
			Entry("with too many positional arguments", []string{"1", "2"}, "arg(s)"),
			Entry("with both a file and a code argument", []string{"--file", snippetFile, snippet}, "one input source"),
			Entry("with both a file and stdin", []string{"-f", snippetFile, "-"}, "one input source"),
			Entry("with an empty file name", []string{"--file="}, "non-empty path"),
			Entry("with an unreadable file", []string{"-f", missingFile}, missingFile),
		)
	}, Entry("eval", false), Entry("session eval", true))
})

var _ = Describe("Positions in CLI diagnostics", Ordered, ContinueOnFailure, func() {
	var binary, root string

	BeforeAll(func(ctx SpecContext) {
		binary = buildCLITestBinary(ctx)
	}, NodeTimeout(sessionTestTimeout))

	BeforeEach(func() {
		root = filepath.Join(GinkgoT().TempDir(), "project with spaces")
		writeWorkspaceFixture(filepath.Join(root, "go.mod"), "module example.com/diagnostics\n\ngo 1.26.4\n")
	})

	run := func(ctx SpecContext, exit int, args ...string) *cliTestResponse {
		GinkgoHelper()
		command := exec.CommandContext(ctx, binary, args...)
		command.Dir = root
		command.Env = append(command.Environ(), "GOWORK=off", "GOPROXY=off")
		return waitCLI(ctx, startCLITestCommand(command), exit)
	}

	expectPosition := func(out *cliTestResponse, kind string, line, column int) {
		GinkgoHelper()
		Expect(out.Error).NotTo(BeNil(), string(out.Body))
		Expect(out.Error.Kind).To(Equal(kind), string(out.Body))
		Expect(out.Error.Position).NotTo(BeNil(), string(out.Body))
		Expect(out.Error.Position.Line).To(Equal(line), string(out.Body))
		Expect(out.Error.Position.Column).To(Equal(column), string(out.Body))
	}

	It("reports compiler locations after imports, blank lines, and indentation", func(ctx SpecContext) {
		out := run(ctx, 1, "eval", "import \"fmt\"\n\n  fmt.NotAFunction()")
		expectPosition(out, "compile", 3, 7)
	}, SpecTimeout(sessionTestTimeout))

	It("counts byte columns for a same-line trailing expression", func(ctx SpecContext) {
		const line = "\tvalue := \"界\"; _ = value; fmt.NotAFunction()"
		out := run(ctx, 1, "eval", "import \"fmt\"\n\n"+line)
		expectPosition(out, "compile", 3, strings.Index(line, "NotAFunction")+1)
	}, SpecTimeout(sessionTestTimeout))

	It("maps syntax errors in a multiline body and within imports", func(ctx SpecContext) {
		out := run(ctx, 1, "eval", "import (\n \"fmt\"\n)\n\n\tif {\n}")
		expectPosition(out, "compile", 5, 5)
		out = run(ctx, 1, "eval", "\n\nimport \"fmt\n")
		expectPosition(out, "compile", 3, 8)
		Expect(out.Error.Message).To(ContainSubstring("not terminated"))
	}, SpecTimeout(sessionTestTimeout))

	It("reports the syntax error inside a hoisted declaration", func(ctx SpecContext) {
		out := run(ctx, 1, "eval", "\n\n\tfunc broken() int {\n\t\treturn ]\n\t}")
		expectPosition(out, "compile", 4, 10)
	}, SpecTimeout(sessionTestTimeout))

	It("maps an explicit import diagnostic to the original specification", func(ctx SpecContext) {
		out := run(ctx, 1, "eval", "\n\timport \"example.com/missing\"")
		expectPosition(out, "compile", 2, 9)

		out = run(ctx, 1, "eval", "\n\timport missing \"example.com/missing\"\nmissing.Value")
		expectPosition(out, "compile", 2, 9)
	}, SpecTimeout(sessionTestTimeout))

	It("reports :type positions in the complete command", func(ctx SpecContext) {
		const command = "\n\t:type  \tmissingSymbol"
		out := run(ctx, 1, "eval", command)
		expectPosition(out, "compile", 2, strings.Index(command, "missingSymbol"))
		const invalid = "  :type 1 + )"
		out = run(ctx, 1, "eval", invalid)
		expectPosition(out, "compile", 1, strings.Index(invalid, ")")+1)
	}, SpecTimeout(sessionTestTimeout))

	It("uses the original coordinates of a session entry replayed by eval and :type", func(ctx SpecContext) {
		apiPath := filepath.Join(root, "api", "api.go")
		writeWorkspaceFixture(apiPath, "package api\nfunc Pick() int { return 1 }\n")
		id := run(ctx, 0, "session", "start").SessionID
		const input = "import (\n \"example.com/diagnostics/api\"\n)\n\n\tvalue := api.Pick()"
		run(ctx, 0, "session", "eval", id, input)
		writeWorkspaceFixture(apiPath, "package api\nfunc Other() int { return 2 }\n")

		for _, snippet := range []string{"1 + 2", ":type 1 + 2"} {
			out := run(ctx, 1, "session", "eval", id, snippet)
			expectPosition(out, "compile", 5, 15)
			Expect(out.Error.Message).To(ContainSubstring("session entry 0"))
		}

		writeWorkspaceFixture(apiPath, "package api\nfunc Pick() int { panic(\"replay\") }\n")
		replayed := run(ctx, 1, "session", "eval", id, "1 + 2")
		Expect(replayed.Error).NotTo(BeNil(), string(replayed.Body))
		Expect(replayed.Error.Kind).To(Equal("panic"))
		Expect(replayed.Error.Stack).To(ContainElement("session entry[0]:5"), string(replayed.Body))
		writeWorkspaceFixture(apiPath, "package api\nfunc Other() int { return 2 }\n")

		statePath := filepath.Join(root, ".replai", "sessions", id+".json")
		data, err := os.ReadFile(statePath)
		Expect(err).NotTo(HaveOccurred())
		var state map[string]json.RawMessage
		Expect(json.Unmarshal(data, &state)).To(Succeed())
		state["entries"] = json.RawMessage(`[{"kind":"stmt","source":"value := api.Pick()","defined":{"value":"int"}}]`)
		legacy, err := json.Marshal(state)
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(statePath, legacy, 0o600)).To(Succeed())

		out := run(ctx, 1, "session", "eval", id, "1 + 2")
		expectPosition(out, "compile", 1, 14)
		Expect(out.Error.Message).To(ContainSubstring("session entry 0"))
	}, SpecTimeout(sessionTestTimeout))

	It("maps recovered and unrecovered panic frames under paths containing spaces", func(ctx SpecContext) {
		const prefix = "import (\n \"fmt\"\n)\n\n"
		out := run(ctx, 1, "eval", prefix+"\t_ = fmt.Sprint(1); func() { panic(\"boom\") }()")
		Expect(out.Error).NotTo(BeNil(), string(out.Body))
		Expect(out.Error.Kind).To(Equal("panic"))
		Expect(out.Error.Stack).To(ContainElement("snippet:5"), string(out.Body))

		out = run(ctx, 1, "eval", prefix+"\tgo func() { panic(\"boom\") }()\nselect {}")
		Expect(out.Error).NotTo(BeNil(), string(out.Body))
		Expect(out.Error.Kind).To(Equal("runtime"))
		Expect(out.Error.Stack).To(ContainElement("snippet:5"), string(out.Body))
	}, SpecTimeout(sessionTestTimeout))
})
