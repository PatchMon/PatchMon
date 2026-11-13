//go:build !linux && !darwin

package vulninv

import (
	"context"
	"errors"
	"runtime"
	"time"
)

func platformCollectors() []collector {
	return []collector{{name: "os", timeout: time.Second, fn: func(context.Context, *Inventory) error {
		return errors.New("unsupported os: " + runtime.GOOS)
	}}}
}
