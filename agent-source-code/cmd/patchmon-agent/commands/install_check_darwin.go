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
