package middleware

import (
	"context"
	"errors"
	"fmt"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestTheCountsInMemoryAreBoundedForEachContext(t *testing.T) {
	var l localCounts
	in := func(host string) context.Context {
		return hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: host})
	}
	for i := range maxLocalCounts {
		if _, _, err := l.add(in("a"), fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := l.add(in("a"), "one more"); !errors.Is(err, errLocalCountsFull) {
		t.Errorf("one more entry: %v", err)
	}
	if n, _, err := l.add(in("a"), "7"); err != nil || n != 2 {
		t.Errorf("an entry that is there: %d %v", n, err)
	}
	if n, _, err := l.add(in("b"), "7"); err != nil || n != 1 {
		t.Errorf("another context: %d %v", n, err)
	}
}
