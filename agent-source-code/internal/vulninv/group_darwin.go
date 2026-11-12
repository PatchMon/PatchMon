//go:build darwin

package vulninv

import (
	"context"

	"patchmon-agent/internal/procgroup"
)

var groups = procgroup.Default

func trackGroup(ctx context.Context) (context.Context, func()) { return groups.Track(ctx) }

func stopping() bool { return groups.Stopping() }
