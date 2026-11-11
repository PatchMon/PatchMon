package vulninv

import (
	"context"
	"fmt"
	"time"
)

type collector struct {
	name    string
	timeout time.Duration
	fn      func(ctx context.Context, inv *Inventory) error
}

// Collect runs every collector for this OS. It never fails: each collector's error lands in CollectorErrors.
func Collect(ctx context.Context, opts Options) *Inventory {
	inv := newInventory(opts.AgentVersion)
	inv.CollectedAt = time.Now().UTC().Format(time.RFC3339)
	for _, c := range platformCollectors() {
		if ctx.Err() != nil {
			inv.addError(c.name, ctx.Err())
			continue
		}
		runOne(ctx, inv, c)
	}
	inv.Bound()
	return inv
}

func runOne(parent context.Context, inv *Inventory, c collector) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			inv.addError(c.name, fmt.Errorf("panic: %v", r))
		}
	}()
	if err := c.fn(ctx, inv); err != nil {
		inv.addError(c.name, err)
	}
}

func (inv *Inventory) addError(name string, err error) {
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	inv.CollectorErrors = append(inv.CollectorErrors, CollectorError{Collector: name, Error: msg})
}
