package cmd

import (
	"debug/buildinfo"
	"encoding/json"
	"os/exec"
	"runtime/debug"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Version CLI", func() {
	It("prints the executable's main module version as JSON", func(ctx SpecContext) {
		binary := buildCLITestBinary(ctx)
		info, err := buildinfo.ReadFile(binary)
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Main.Version).NotTo(BeEmpty())

		command := exec.CommandContext(ctx, binary, "version")
		result := waitCLI(ctx, startCLITestCommand(command), 0)
		var out versionOut
		Expect(json.Unmarshal(result.Body, &out)).To(Succeed())
		Expect(out.Version).To(Equal(info.Main.Version))
	}, SpecTimeout(sessionTestTimeout))
})

var _ = Describe("Version from build information", func() {
	DescribeTable("preserves the main module version",
		func(version string) {
			info := &debug.BuildInfo{Main: debug.Module{Version: version}}
			Expect(buildVersion(info, true)).To(Equal(version))
		},
		Entry("release tag", "v0.0.5"),
		Entry("pseudo-version", "v0.0.5-0.20260615120000-0123456789ab"),
		Entry("dirty version", "v0.0.5+dirty"),
		Entry("development version", "(devel)"),
	)

	DescribeTable("uses the development version when no version is available",
		func(info *debug.BuildInfo, ok bool) {
			Expect(buildVersion(info, ok)).To(Equal("(devel)"))
		},
		Entry("empty version", &debug.BuildInfo{}, true),
		Entry("missing build information", nil, false),
	)
})
