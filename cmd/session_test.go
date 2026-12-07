package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	sessionTestTimeout = 90 * time.Second
	sessionLockProbe   = 500 * time.Millisecond
)

type cliTestResponse struct {
	OK        bool   `json:"ok"`
	SessionID string `json:"session_id"`
	Type      string `json:"type"`
	Value     *struct {
		JSON json.RawMessage `json:"json"`
	} `json:"value"`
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
	response := &cliTestResponse{}
	Expect(json.Unmarshal(result.Stdout, response)).To(Succeed(), string(result.Stdout)+result.Stderr)
	Expect(response.OK).To(Equal(exit == 0), string(result.Stdout))
	return response
}

var _ = Describe("Session CLI", Ordered, ContinueOnFailure, func() {
	var binary, root string

	BeforeAll(func(ctx SpecContext) {
		binary = filepath.Join(GinkgoT().TempDir(), "replai")
		build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", binary, "..")
		out, err := build.CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), string(out))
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
})
