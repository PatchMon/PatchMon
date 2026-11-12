//go:build darwin

package commands

import (
	"os"
	"os/signal"
	"syscall"

	"patchmon-agent/internal/procgroup"
)

// installGroupStopHook kills every tracked process group when launchd stops the agent, then dies of the same signal.
func installGroupStopHook() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		sig := <-ch
		procgroup.StopAll()
		signal.Reset(sig)
		_ = syscall.Kill(os.Getpid(), sig.(syscall.Signal))
	}()
}
