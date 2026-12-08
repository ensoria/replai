package project_test

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/ensoria/replai/internal/project"
)

var _ = Describe("EnsureSiblingWork", func() {
	var parent, root string

	BeforeEach(func() {
		GinkgoT().Setenv("GOWORK", "")
		var err error
		parent, err = filepath.EvalSymlinks(GinkgoT().TempDir())
		Expect(err).NotTo(HaveOccurred())
		root = filepath.Join(parent, "app")
		writeFile(filepath.Join(root, "go.mod"), "module example.com/app\n\ngo 1.24.2\n")
	})

	It("generates a workspace listing the project and its siblings with absolute paths", func() {
		writeFile(filepath.Join(parent, "lib", "go.mod"), "module example.com/lib\n\ngo 1.25.0\n")
		p, err := project.Find(root)
		Expect(err).NotTo(HaveOccurred())
		Expect(p.EnsureLayout()).To(Succeed())

		created, err := p.EnsureSiblingWork("example.com/lib")
		Expect(err).NotTo(HaveOccurred())
		Expect(created).To(BeTrue())

		data, err := os.ReadFile(p.GoWorkPath())
		Expect(err).NotTo(HaveOccurred())
		content := string(data)
		Expect(content).To(ContainSubstring("go 1.25.0"))
		Expect(content).To(ContainSubstring(root))
		Expect(content).To(ContainSubstring(filepath.Join(parent, "lib")))
	})

	DescribeTable("handles malformed sibling modules according to the requested import", func(brokenRequested bool) {
		brokenDir := filepath.Join(parent, "broken")
		writeFile(filepath.Join(brokenDir, "go.mod"), "module example.com/broken\n\ngo invalid\n")
		writeFile(filepath.Join(parent, "lib", "go.mod"), "module example.com/lib\n\ngo 1.26.4\n")
		p, err := project.Find(root)
		Expect(err).NotTo(HaveOccurred())
		Expect(p.EnsureLayout()).To(Succeed())

		if brokenRequested {
			created, err := p.EnsureSiblingWork("example.com/broken/subpkg")
			Expect(err).To(MatchError(ContainSubstring(filepath.Join(brokenDir, "go.mod"))))
			Expect(created).To(BeFalse())
			Expect(p.GoWorkPath()).NotTo(BeAnExistingFile())
			return
		}
		created, err := p.EnsureSiblingWork("example.com/lib/subpkg")
		Expect(err).NotTo(HaveOccurred())
		Expect(created).To(BeTrue())
		body, err := os.ReadFile(p.GoWorkPath())
		Expect(err).NotTo(HaveOccurred())
		Expect(string(body)).To(ContainSubstring(filepath.Join(parent, "lib")))
		Expect(string(body)).NotTo(ContainSubstring(brokenDir))
	},
		Entry("the requested sibling is malformed", true),
		Entry("an unrelated sibling is malformed", false),
	)

	It("does nothing when there are no sibling modules", func() {
		p, err := project.Find(root)
		Expect(err).NotTo(HaveOccurred())
		Expect(p.EnsureLayout()).To(Succeed())

		created, err := p.EnsureSiblingWork("example.com/lib")
		Expect(err).NotTo(HaveOccurred())
		Expect(created).To(BeFalse())
	})

	It("does nothing when the project has its own go.work", func() {
		writeFile(filepath.Join(root, "go.work"), "go 1.24.2\n\nuse .\n")
		writeFile(filepath.Join(parent, "lib", "go.mod"), "module example.com/lib\n")
		p, err := project.Find(root)
		Expect(err).NotTo(HaveOccurred())
		created, err := p.EnsureSiblingWork("example.com/lib")
		Expect(err).NotTo(HaveOccurred())
		Expect(created).To(BeFalse())
	})
})

var _ = Describe("WorkEnv", func() {
	It("selects the generated workspace on the next project lookup", func() {
		GinkgoT().Setenv("GOWORK", "")
		parent, err := filepath.EvalSymlinks(GinkgoT().TempDir())
		Expect(err).NotTo(HaveOccurred())
		root := filepath.Join(parent, "app")
		writeFile(filepath.Join(root, "go.mod"), "module example.com/app\n")
		p, err := project.Find(root)
		Expect(err).NotTo(HaveOccurred())
		Expect(p.WorkEnv()).To(ContainElement("GOWORK="))

		Expect(p.EnsureLayout()).To(Succeed())
		writeFile(p.GoWorkPath(), "go 1.24.2\n\nuse ..\n")
		selected, err := project.Find(root)
		Expect(err).NotTo(HaveOccurred())
		Expect(selected.WorkEnv()).To(ContainElement("GOWORK=" + selected.GoWorkPath()))
	})
})
