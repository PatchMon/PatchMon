//go:build !linux && !windows

package commands

import "os"

func becomeRootWithEffectiveUID(int) { os.Exit(4) }
