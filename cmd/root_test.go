package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	siblingImport = `import "example.com/lib"
lib.Answer()`
)

func writeWorkspaceFixture(path, content string) {
	GinkgoHelper()
	Expect(os.MkdirAll(filepath.Dir(path), 0o755)).To(Succeed())
	Expect(os.WriteFile(path, []byte(content), 0o644)).To(Succeed())
}

var _ = Describe("Workspace selection by the CLI", Ordered, ContinueOnFailure, func() {
	var binary, root, app, lib, generated string

	BeforeAll(func(ctx SpecContext) {
		binary = buildCLITestBinary(ctx)
	}, NodeTimeout(sessionTestTimeout))

	BeforeEach(func() {
		var err error
		root, err = filepath.EvalSymlinks(GinkgoT().TempDir())
		Expect(err).NotTo(HaveOccurred())
		app = filepath.Join(root, "test workspace", "app")
		lib = filepath.Join(root, "test workspace", "lib with spaces")
		generated = filepath.Join(app, ".replai", "go.work")
		writeWorkspaceFixture(filepath.Join(app, "go.mod"), "module example.com/app\n\ngo 1.26.4\n")
		writeWorkspaceFixture(filepath.Join(lib, "go.mod"), "module example.com/lib\n\ngo 1.26.4 // used by the workspace\n")
		writeWorkspaceFixture(filepath.Join(lib, "lib.go"), "package lib\nfunc Answer() int { return 42 }\n")
	})

	start := func(ctx SpecContext, dir, gowork string, args ...string) <-chan *cliTestResult {
		GinkgoHelper()
		command := exec.CommandContext(ctx, binary, args...)
		command.Dir = dir
		command.Env = append(command.Environ(), "GOWORK="+gowork, "GOPROXY=off")
		return startCLITestCommand(command)
	}

	It("publishes a usable workspace for parallel explicit sibling imports with spaces", func(ctx SpecContext) {
		var processes []<-chan *cliTestResult
		for range 4 {
			processes = append(processes, start(ctx, app, "", "eval", siblingImport))
		}
		for _, done := range processes {
			result := waitCLI(ctx, done, 0)
			Expect(result.Value).NotTo(BeNil())
			Expect(string(result.Value.JSON)).To(Equal("42"))
		}
		typeResult := waitCLI(ctx, start(ctx, app, "", "eval", ":type lib.Answer()"), 0)
		Expect(typeResult.Type).To(Equal("int"))
		funcs := waitCLI(ctx, start(ctx, app, "", "eval", ":funcs example.com/lib"), 0)
		Expect(string(funcs.Body)).To(ContainSubstring(`"name":"Answer"`))
		misspelled := waitCLI(ctx, start(ctx, app, "", "eval", `import "example.com/lib"
lib.Anser()`), 1)
		Expect(misspelled.Error).NotTo(BeNil())
		Expect(misspelled.Error.Suggestion).To(ContainSubstring("did you mean lib.Answer"))
		dir, err := os.ReadDir(filepath.Dir(generated))
		Expect(err).NotTo(HaveOccurred())
		for _, entry := range dir {
			Expect(entry.Name()).NotTo(HavePrefix(".go.work-"))
		}
	}, SpecTimeout(sessionTestTimeout))

	It("honors GOWORK=off even when a generated workspace exists", func(ctx SpecContext) {
		waitCLI(ctx, start(ctx, app, "off", "eval", siblingImport), 1)
		Expect(generated).NotTo(BeAnExistingFile())

		body := fmt.Sprintf("go 1.26.4\nuse (\n%s\n%s\n)\n", strconv.Quote(app), strconv.Quote(lib))
		writeWorkspaceFixture(generated, body)
		result := waitCLI(ctx, start(ctx, app, "off", "eval", siblingImport), 1)
		Expect(result.Error).NotTo(BeNil())
		Expect(result.Error.Message).To(ContainSubstring("example.com/lib"))
		Expect(string(waitCLI(ctx, start(ctx, app, "off", "eval", "1 + 2"), 0).Value.JSON)).To(Equal("3"))
		after, err := os.ReadFile(generated)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(after)).To(Equal(body))
	}, SpecTimeout(sessionTestTimeout))

	DescribeTable("prefers a user workspace over a generated workspace", func(ctx SpecContext, explicit bool) {
		writeWorkspaceFixture(generated, fmt.Sprintf("go 1.26.4\nuse (\n%s\n%s\n)\n", strconv.Quote(app), strconv.Quote(lib)))
		alternate := filepath.Join(root, "alternate")
		writeWorkspaceFixture(filepath.Join(alternate, "go.mod"), "module example.com/lib\n\ngo 1.26.4\n")
		writeWorkspaceFixture(filepath.Join(alternate, "lib.go"), "package lib\nfunc Answer() string { return \"other\" }\n")
		path := filepath.Join(filepath.Dir(app), "go.work")
		var setting string
		if explicit {
			path = filepath.Join(root, "my.work")
			setting = path
			writeWorkspaceFixture(filepath.Join(filepath.Dir(app), "go.work"), fmt.Sprintf("go 1.26.4\nuse %s\n", strconv.Quote(app)))
		}
		writeWorkspaceFixture(path, fmt.Sprintf("go 1.26.4\nuse (\n%s\n%s\n)\n", strconv.Quote(app), strconv.Quote(alternate)))

		evaluated := waitCLI(ctx, start(ctx, app, setting, "eval", siblingImport), 0)
		Expect(evaluated.Value).NotTo(BeNil())
		Expect(string(evaluated.Value.JSON)).To(Equal(`"other"`))
		typed := waitCLI(ctx, start(ctx, app, setting, "eval", ":type lib.Answer()"), 0)
		Expect(typed.Type).To(Equal("string"))
		funcs := waitCLI(ctx, start(ctx, app, setting, "eval", ":funcs example.com/lib"), 0)
		Expect(string(funcs.Body)).To(ContainSubstring("func lib.Answer() string"))
	},
		Entry("parent go.work", false, SpecTimeout(sessionTestTimeout)),
		Entry("explicit GOWORK", true, SpecTimeout(sessionTestTimeout)),
	)

	It("reports a malformed explicit workspace even when a generated workspace works", func(ctx SpecContext) {
		writeWorkspaceFixture(generated, fmt.Sprintf("go 1.26.4\nuse (\n%s\n%s\n)\n", strconv.Quote(app), strconv.Quote(lib)))
		path := filepath.Join(root, "broken.work")
		writeWorkspaceFixture(path, "invalid directive\n")
		for _, input := range []string{siblingImport, ":type 1+2", ":funcs example.com/lib"} {
			result := waitCLI(ctx, start(ctx, app, path, "eval", input), 1)
			Expect(result.Error).NotTo(BeNil())
			Expect(result.Error.Message).To(ContainSubstring("broken.work"))
		}
	}, SpecTimeout(sessionTestTimeout))

	It("replaces an older malformed generated workspace on the next explicit import", func(ctx SpecContext) {
		legacy := fmt.Sprintf("go 1.26.4\nuse (\n%s\n%s\n)\n", app, lib)
		writeWorkspaceFixture(generated, legacy)
		result := waitCLI(ctx, start(ctx, app, "", "eval", siblingImport), 0)
		Expect(result.Value).NotTo(BeNil())
		Expect(string(result.Value.JSON)).To(Equal("42"))
		data, err := os.ReadFile(generated)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).To(ContainSubstring(strconv.Quote(lib)))
	}, SpecTimeout(sessionTestTimeout))

	It("does not generate a workspace for a missing dependency outside the sibling modules", func(ctx SpecContext) {
		waitCLI(ctx, start(ctx, app, "", "eval", `import "example.com/unrelated"
unrelated.Answer()`), 1)
		Expect(generated).NotTo(BeAnExistingFile())
	}, SpecTimeout(sessionTestTimeout))

	It("requires a member module for evaluation and sessions at a workspace root", func(ctx SpecContext) {
		writeWorkspaceFixture(filepath.Join(root, "go.work"), fmt.Sprintf("go 1.26.4\nuse %s\n", strconv.Quote(app)))
		for _, args := range [][]string{{"eval", "1+2"}, {"eval", ":type 1+2"}, {"session", "start"}} {
			result := waitCLI(ctx, start(ctx, root, "", args...), 2)
			Expect(result.Error).NotTo(BeNil())
			Expect(result.Error.Message).To(ContainSubstring("workspace member"))
		}
	}, SpecTimeout(sessionTestTimeout))

	It("auto-imports from the member module through a symlink", func(ctx SpecContext) {
		writeWorkspaceFixture(filepath.Join(app, "pkg", "widget", "widget.go"), "package widget\nfunc Answer() int { return 42 }\n")
		writeWorkspaceFixture(filepath.Join(root, "go.work"), fmt.Sprintf("go 1.26.4\nuse %s\n", strconv.Quote(app)))
		alias := filepath.Join(root, "module-link")
		Expect(os.Symlink(app, alias)).To(Succeed())
		for _, dir := range []string{alias, filepath.Join(alias, "pkg", "widget")} {
			value := waitCLI(ctx, start(ctx, dir, "", "eval", "widget.Answer()"), 0)
			Expect(value.Value).NotTo(BeNil())
			Expect(string(value.Value.JSON)).To(Equal("42"))
			typed := waitCLI(ctx, start(ctx, dir, "", "eval", ":type widget.Answer()"), 0)
			Expect(typed.Type).To(Equal("int"))
		}
	}, SpecTimeout(sessionTestTimeout))
})
