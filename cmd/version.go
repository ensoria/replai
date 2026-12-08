package cmd

import (
	"runtime/debug"

	"github.com/spf13/cobra"
)

const developmentVersion = "(devel)"

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the replai version",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		printJSON(&versionOut{OK: true, Version: buildVersion(debug.ReadBuildInfo())})
	},
}

func buildVersion(info *debug.BuildInfo, ok bool) string {
	if !ok || info.Main.Version == "" {
		return developmentVersion
	}
	return info.Main.Version
}

type versionOut struct {
	OK      bool   `json:"ok"`
	Version string `json:"version"`
}
