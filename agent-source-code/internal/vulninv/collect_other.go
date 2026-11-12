//go:build !linux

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
