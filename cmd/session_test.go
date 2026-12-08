package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	sessionTestTimeout = 90 * time.Second
	sessionLockProbe   = 500 * time.Millisecond
)

type cliTestValue struct {
	JSON json.RawMessage `json:"json"`
}

type cliTestResponse struct {
	Body            []byte          `json:"-"`
	OK              bool            `json:"ok"`
	SessionID       string          `json:"session_id"`
	Type            string          `json:"type"`
	Stdout          string          `json:"stdout"`
	Value           *cliTestValue   `json:"value"`
	Values          []*cliTestValue `json:"values"`
	Truncated       bool            `json:"truncated"`
	TruncatedFields []string        `json:"truncated_fields"`
	Error           *struct {
		Kind       string `json:"kind"`
		Message    string `json:"message"`
		Suggestion string `json:"suggestion"`
		Position   *struct {
			Line   int `json:"line"`
			Column int `json:"column"`
		} `json:"position"`
		Stack []string `json:"stack"`
	} `json:"error"`
	Vars []struct {
		Name string `json:"name"`
	} `json:"vars"`
	Log []json.RawMessage `json:"log"`
}

type cliTestResult struct {
	Stdout []byte
	Stderr string
	Err    error
}

func waitCLI(ctx SpecContext, done <-chan *cliTestResult, exit int) *cliTestResponse {
	GinkgoHelper()
	var result *cliTestResult
	Eventually(ctx, done).WithTimeout(sessionTestTimeout).Should(Receive(&result))
	var exitErr *exec.ExitError
	switch {
	case errors.As(result.Err, &exitErr):
		Expect(exitErr.ExitCode()).To(Equal(exit), string(result.Stdout)+result.Stderr)
	default:
		Expect(result.Err).NotTo(HaveOccurred())
		Expect(exit).To(BeZero(), string(result.Stdout)+result.Stderr)
	}
	Expect(result.Stdout).To(HaveSuffix("\n"))
	response := &cliTestResponse{Body: bytes.TrimSuffix(result.Stdout, []byte{'\n'})}
	Expect(json.Unmarshal(result.Stdout, response)).To(Succeed(), string(result.Stdout)+result.Stderr)
	Expect(response.OK).To(Equal(exit == 0), string(result.Stdout))
	return response
}

func buildCLITestBinary(ctx SpecContext) string {
	GinkgoHelper()
	binary := filepath.Join(GinkgoT().TempDir(), "replai")
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", binary, "..")
	out, err := build.CombinedOutput()
	Expect(err).NotTo(HaveOccurred(), string(out))
	return binary
}

func startCLITestCommand(command *exec.Cmd) <-chan *cliTestResult {
	GinkgoHelper()
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	Expect(command.Start()).To(Succeed())
	done := make(chan *cliTestResult, 1)
	go func() {
		err := command.Wait()
		done <- &cliTestResult{Stdout: stdout.Bytes(), Stderr: stderr.String(), Err: err}
	}()
	return done
}

var _ = Describe("Session CLI", Ordered, ContinueOnFailure, func() {
	var binary, root string

	BeforeAll(func(ctx SpecContext) {
		binary = buildCLITestBinary(ctx)
	}, NodeTimeout(sessionTestTimeout))

	BeforeEach(func() {
		var err error
		root, err = filepath.EvalSymlinks(GinkgoT().TempDir())
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/sessiontest\n\ngo 1.26.4\n"), 0o644)).To(Succeed())
	})

	startCLI := func(ctx SpecContext, args ...string) <-chan *cliTestResult {
		GinkgoHelper()
		command := exec.CommandContext(ctx, binary, args...)
		command.Dir = root
		command.Env = append(command.Environ(), "GOWORK=off")
		return startCLITestCommand(command)
	}

	startSession := func(ctx SpecContext) string {
		GinkgoHelper()
		result := waitCLI(ctx, startCLI(ctx, "session", "start"), 0)
		Expect(result.SessionID).NotTo(BeEmpty())
		return result.SessionID
	}

	startHeldEvaluation := func(ctx SpecContext, id string) <-chan *cliTestResult {
		GinkgoHelper()
		const snippet = `import ("os"; "time")
if err := os.WriteFile("started", nil, 0600); err != nil { panic(err) }
for {
	if _, err := os.Stat("release"); err == nil { break }
	time.Sleep(time.Millisecond)
}
x := 42`
		done := startCLI(ctx, "session", "eval", id, snippet)
		DeferCleanup(func() {
			_ = os.WriteFile(filepath.Join(root, "release"), nil, 0o600)
		})
		Eventually(ctx, func() error {
			_, err := os.Stat(filepath.Join(root, "started"))
			return err
		}).WithTimeout(20 * time.Second).Should(Succeed())
		return done
	}

	It("isolates concurrent values and static types in the same module", func(ctx SpecContext) {
		a, b := startSession(ctx), startSession(ctx)
		snippets := []struct {
			Args []string
			Want string
		}{
			{[]string{"eval", "123"}, "123"},
			{[]string{"eval", "456"}, "456"},
			{[]string{"session", "eval", a, "789"}, "789"},
			{[]string{"session", "eval", b, "101112"}, "101112"},
			{[]string{"eval", ":type int(15)"}, "int"},
			{[]string{"eval", `:type string("abc")`}, "string"},
		}
		processes := make([]<-chan *cliTestResult, 0, len(snippets))
		for _, snippet := range snippets {
			processes = append(processes, startCLI(ctx, snippet.Args...))
		}
		for i, done := range processes {
			resp := waitCLI(ctx, done, 0)
			actual := resp.Type
			if resp.Value != nil {
				actual = string(resp.Value.JSON)
			}
			Expect(actual).To(Equal(snippets[i].Want), fmt.Sprint(snippets[i].Args))
		}
		waitCLI(ctx, startCLI(ctx, "eval", "fmt.Println(1)"), 0)
		waitCLI(ctx, startCLI(ctx, "eval", "notDefined"), 1)
		entries, err := os.ReadDir(filepath.Join(root, ".replai", "run"))
		Expect(err).NotTo(HaveOccurred())
		Expect(entries).To(BeEmpty())
	}, SpecTimeout(sessionTestTimeout))

	It("ends a session after its in-flight evaluation and keeps it ended", func(ctx SpecContext) {
		id := startSession(ctx)
		evaluated := startHeldEvaluation(ctx, id)
		ended := startCLI(ctx, "session", "end", id)
		Consistently(ctx, ended).WithTimeout(sessionLockProbe).ShouldNot(Receive())
		Expect(os.WriteFile(filepath.Join(root, "release"), nil, 0o600)).To(Succeed())
		waitCLI(ctx, evaluated, 0)
		waitCLI(ctx, ended, 0)

		waitCLI(ctx, startCLI(ctx, "session", "eval", id, "43"), 2)
		waitCLI(ctx, startCLI(ctx, "session", "vars", id), 2)
		waitCLI(ctx, startCLI(ctx, "session", "log", id), 2)
		_, err := os.Stat(filepath.Join(root, ".replai", "sessions", id+".lock"))
		Expect(err).NotTo(HaveOccurred())
	}, SpecTimeout(sessionTestTimeout))

	It("serializes later evaluations and readers with an in-flight evaluation", func(ctx SpecContext) {
		id := startSession(ctx)
		first := startHeldEvaluation(ctx, id)
		second := startCLI(ctx, "session", "eval", id, "x + 1")
		vars := startCLI(ctx, "session", "vars", id)
		log := startCLI(ctx, "session", "log", id)
		Consistently(ctx, second).WithTimeout(sessionLockProbe).ShouldNot(Receive())
		Consistently(ctx, vars).WithTimeout(sessionLockProbe).ShouldNot(Receive())
		Consistently(ctx, log).WithTimeout(sessionLockProbe).ShouldNot(Receive())
		Expect(os.WriteFile(filepath.Join(root, "release"), nil, 0o600)).To(Succeed())
		waitCLI(ctx, first, 0)
		later := waitCLI(ctx, second, 0)
		Expect(later.Value).NotTo(BeNil())
		Expect(string(later.Value.JSON)).To(Equal("43"))
		state := waitCLI(ctx, vars, 0)
		Expect(state.Vars).To(HaveLen(1))
		Expect(state.Vars[0].Name).To(Equal("x"))
		Expect(waitCLI(ctx, log, 0).Log).NotTo(BeEmpty())

		waitCLI(ctx, startCLI(ctx, "session", "eval", id, "x = false"), 1)
		Expect(waitCLI(ctx, startCLI(ctx, "session", "log", id), 0).Log).To(HaveLen(3))
		Expect(waitCLI(ctx, startCLI(ctx, "session", "vars", id), 0).Vars).To(HaveLen(1))
	}, SpecTimeout(sessionTestTimeout))

	It("checks output limits before resolving input or mutating a session", func(ctx SpecContext) {
		id := startSession(ctx)
		for _, limit := range []string{"255", "-1"} {
			bad := waitCLI(ctx, startCLI(ctx, "eval", "--max-output", limit, "-f", "missing-file"), 2)
			Expect(bad.Error).NotTo(BeNil())
			Expect(bad.Error.Message).To(ContainSubstring("--max-output"))
			waitCLI(ctx, startCLI(ctx, "session", "eval", id, "--max-output", limit, "x := 42"), 2)
		}
		Expect(waitCLI(ctx, startCLI(ctx, "session", "vars", id), 0).Vars).To(BeEmpty())
		Expect(waitCLI(ctx, startCLI(ctx, "session", "log", id), 0).Log).To(BeEmpty())
		missing := waitCLI(ctx, startCLI(ctx, "eval", "--max-output", "256", "-f", strings.Repeat("path/", 100)+"missing"), 2)
		Expect(len(missing.Body)).To(BeNumerically("<=", 256))
		Expect(missing.Error).NotTo(BeNil())
		Expect(missing.Error.Kind).To(Equal("internal"))
		Expect(missing.Truncated).To(BeTrue())
		bad := waitCLI(ctx, startCLI(ctx, "session", "end", id, "--max-output", "256"), 2)
		Expect(bad.Error).NotTo(BeNil())
		Expect(bad.Error.Message).To(ContainSubstring("unknown flag"))
		Expect(waitCLI(ctx, startCLI(ctx, "session", "vars", id), 0).Vars).To(BeEmpty())
	}, SpecTimeout(sessionTestTimeout))

	It("applies the byte limit to JSON bodies while leaving CLI help complete", func(ctx SpecContext) {
		full := waitCLI(ctx, startCLI(ctx, "eval", "--max-output", "0", ":help"), 0)
		Expect(len(full.Body)).To(BeNumerically(">", 256))
		exact := waitCLI(ctx, startCLI(ctx, "eval", "--max-output", strconv.Itoa(len(full.Body)), ":help"), 0)
		Expect(exact.Body).To(Equal(full.Body))
		for _, limit := range []int{len(full.Body) - 1, 256} {
			trimmed := waitCLI(ctx, startCLI(ctx, "eval", "--max-output", strconv.Itoa(limit), ":help"), 0)
			Expect(len(trimmed.Body)).To(BeNumerically("<=", limit))
			Expect(trimmed.Truncated).To(BeTrue())
			Expect(trimmed.TruncatedFields).To(ContainElement("meta"))
		}
		help := waitCLI(ctx, startCLI(ctx, "eval", "--max-output", "256", "--help", "--json"), 0)
		Expect(len(help.Body)).To(BeNumerically(">", 256))
		Expect(help.Truncated).To(BeFalse())
	}, SpecTimeout(sessionTestTimeout))

	It("preserves the error kind and exit code at the minimum output limit", func(ctx SpecContext) {
		cases := []struct {
			Input   string
			Kind    string
			Exit    int
			Timeout string
		}{
			{Input: strings.Repeat("undefinedName", 60), Kind: "compile", Exit: 1},
			{Input: `panic(strings.Repeat("\x00", 6000))`, Kind: "panic", Exit: 1},
			{Input: ":" + strings.Repeat("unknown", 100), Kind: "internal", Exit: 2},
			{Input: `fmt.Print(strings.Repeat("界\x00", 800))
for {}`, Kind: "timeout", Exit: 124, Timeout: "1s"},
		}
		for _, tc := range cases {
			args := []string{"eval", "--max-output", "256"}
			if tc.Timeout != "" {
				args = append(args, "--timeout", tc.Timeout)
			}
			out := waitCLI(ctx, startCLI(ctx, append(args, tc.Input)...), tc.Exit)
			Expect(len(out.Body)).To(BeNumerically("<=", 256))
			Expect(out.Error).NotTo(BeNil())
			Expect(out.Error.Kind).To(Equal(tc.Kind))
			Expect(out.Error.Message).NotTo(BeEmpty())
		}
	}, SpecTimeout(sessionTestTimeout))

	It("records a shortened success response together with the updated session", func(ctx SpecContext) {
		id := startSession(ctx)
		name := strings.Repeat("variable", 40)
		evaluated := waitCLI(ctx, startCLI(ctx, "session", "eval", id, "--max-output", "256", name+" := 42"), 0)
		Expect(len(evaluated.Body)).To(BeNumerically("<=", 256))
		Expect(evaluated.Truncated).To(BeTrue())
		Expect(evaluated.TruncatedFields).To(ContainElement("envelope"))
		history := waitCLI(ctx, startCLI(ctx, "session", "log", id), 0)
		Expect(history.Log).To(HaveLen(1))
		record := &struct{ Output json.RawMessage }{}
		Expect(json.Unmarshal(history.Log[0], record)).To(Succeed())
		Expect(record.Output).To(MatchJSON(evaluated.Body))
		state := waitCLI(ctx, startCLI(ctx, "session", "vars", id), 0)
		Expect(state.Vars).To(HaveLen(1))
		Expect(state.Vars[0].Name).To(Equal(name))
		vars := waitCLI(ctx, startCLI(ctx, "session", "vars", id, "--max-output", "256"), 0)
		Expect(len(vars.Body)).To(BeNumerically("<=", 256))
		Expect(vars.TruncatedFields).To(ContainElement("meta"))
	}, SpecTimeout(sessionTestTimeout))

	It("reports the child's value JSON limit even when the parent limit is disabled", func(ctx SpecContext) {
		for _, tc := range []struct {
			Input string
			Field string
		}{
			{`strings.Repeat("x", 262143)`, "value.json"},
			{`func() (string, int) { return strings.Repeat("x", 262143), 42 }()`, "values[].json"},
		} {
			result := waitCLI(ctx, startCLI(ctx, "eval", "--max-output", "0", tc.Input), 0)
			Expect(result.Truncated).To(BeTrue())
			Expect(result.TruncatedFields).To(Equal([]string{tc.Field}))
			Expect(result.Body).NotTo(ContainSubstring("json_truncated"))
			if result.Value != nil {
				Expect(result.Value.JSON).To(BeEmpty())
			} else {
				Expect(result.Values).To(HaveLen(2))
				Expect(result.Values[0].JSON).To(BeEmpty())
				Expect(string(result.Values[1].JSON)).To(Equal("42"))
			}
		}
		unsupported := waitCLI(ctx, startCLI(ctx, "eval", "--max-output", "0", "make(chan int)"), 0)
		Expect(unsupported.Value).NotTo(BeNil())
		Expect(unsupported.Value.JSON).To(BeEmpty())
		Expect(unsupported.Truncated).To(BeFalse())
	}, SpecTimeout(sessionTestTimeout))

})
