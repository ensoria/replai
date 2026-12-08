package cmd

import (
	"bytes"
	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/cobra"
)

var _ = Describe("describeCommand (helpjson.go)", func() {
	It("describes the full command tree with flags", func() {
		root := describeCommand(rootCmd)
		Expect(root.Name).To(Equal("replai"))

		var names []string
		for _, sub := range root.Subcommands {
			names = append(names, sub.Name)
		}
		Expect(names).To(ContainElements("eval", "session", "version"))

		var flagNames []string
		for _, f := range root.Flags {
			flagNames = append(flagNames, f.Name)
		}
		Expect(flagNames).To(ContainElements("timeout", "depth", "max-items", "max-str", "restrict"))
		Expect(flagNames).NotTo(ContainElement("max-output"))
	})

	It("documents defaults so agents can self-discover limits", func() {
		root := describeCommand(rootCmd)
		for _, f := range root.Flags {
			if f.Name == "timeout" {
				Expect(f.Default).To(Equal("30s"))
			}
		}
	})

	It("lists max-output only on evaluation and session vars commands", func() {
		supported := []*cobra.Command{evalCmd, sessionEvalCmd, sessionVarsCmd}
		for _, command := range supported {
			Expect(describeCommand(command).Flags).To(ContainElement(
				And(HaveField("Name", "max-output"), HaveField("Default", "16384")),
			), command.CommandPath())
		}
		unsupported := []*cobra.Command{rootCmd, sessionCmd, sessionStartCmd, sessionLogCmd, sessionEndCmd, versionCmd}
		for _, command := range unsupported {
			Expect(describeCommand(command).Flags).NotTo(ContainElement(HaveField("Name", "max-output")), command.CommandPath())
		}
	})

	DescribeTable("lists --file and -f in JSON help for evaluation commands",
		func(command *cobra.Command) {
			var buf bytes.Buffer
			oldOut := command.OutOrStdout()
			command.SetOut(&buf)
			defer command.SetOut(oldOut)

			command.HelpFunc()(command, nil)
			var decoded helpOut
			Expect(json.Unmarshal(buf.Bytes(), &decoded)).To(Succeed())
			Expect(decoded.Command).NotTo(BeNil())
			Expect(decoded.Command.Flags).To(ContainElement(
				And(HaveField("Name", "file"), HaveField("Shorthand", "f")),
			))
		},
		Entry("eval", evalCmd),
		Entry("session eval", sessionEvalCmd),
	)

	It("excludes cobra's auto-generated help and completion commands", func() {
		root := describeCommand(rootCmd)
		for _, sub := range root.Subcommands {
			Expect(sub.Name).NotTo(Equal("help"))
			Expect(sub.Name).NotTo(Equal("completion"))
		}
	})

	It("prints JSON for the default help path", func() {
		var buf bytes.Buffer
		oldOut := rootCmd.OutOrStdout()
		rootCmd.SetOut(&buf)
		defer rootCmd.SetOut(oldOut)

		rootCmd.HelpFunc()(rootCmd, nil)
		var decoded map[string]any
		Expect(json.Unmarshal(buf.Bytes(), &decoded)).To(Succeed())
		Expect(decoded["ok"]).To(Equal(true))
	})
})
