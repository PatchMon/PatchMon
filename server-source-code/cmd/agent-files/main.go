// Command agent-files is "patchmon-server agent-files" without the web interface, for docker/sign-release.sh.
package main

import (
	"os"

	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

func main() { os.Exit(util.AgentFilesCommand(os.Args[1:], os.Stdout, os.Stderr)) }
