//go:build darwin

package commands

import (
	"os"
	"os/signal"
	"syscall"

	"patchmon-agent/internal/homebrew"
)

// installBrewStopHook kills running brew process groups when launchd stops the agent, then dies of the same signal.
func installBrewStopHook() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		sig := <-ch
		homebrew.StopAll()
		signal.Reset(sig)
		_ = syscall.Kill(os.Getpid(), sig.(syscall.Signal))
	}()
}
