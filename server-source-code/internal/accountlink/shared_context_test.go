package accountlink

import (
	"context"
	"log/slog"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestSharedWorkBelongsToOneContext(t *testing.T) {
	s := &Service{log: slog.New(slog.DiscardHandler)}
	in := func(id string) context.Context {
		return hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: id, Host: "acme.example", DatabaseURL: "db-" + id})
	}
	started, finish := make(chan struct{}), make(chan struct{})
	go func() {
		_, _ = shared(in("a"), s, "k", 5*time.Second, func(context.Context) (string, error) { close(started); <-finish; return "a", nil })
	}()
	<-started
	defer close(finish)
	got, err := shared(in("b"), s, "k", 2*time.Second, func(context.Context) (string, error) { return "b", nil })
	if err != nil || got != "b" {
		t.Fatalf("the hostname's new context got %q, %v", got, err)
	}
}
