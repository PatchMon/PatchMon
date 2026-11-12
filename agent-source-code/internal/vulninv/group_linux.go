//go:build linux

package vulninv

import "context"

// Tracking is macOS-only: only the darwin agent installs the stop hook.
func trackGroup(ctx context.Context) (context.Context, func()) { return ctx, func() {} }
