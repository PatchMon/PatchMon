//go:build darwin

package commands

import (
	"context"
	"time"

	"patchmon-agent/internal/macos"
)

func installWarning() *string {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	msg := installWarningText(macos.CheckRootOnlyChain(ctx, macAgentBinary))
	return &msg
}

func installWarningText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error() + "; anyone who can change that path can replace the agent, which runs as root. Fix its ownership and permissions or reinstall the agent."
}
