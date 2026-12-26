package agentregistry

import (
	"testing"
	"time"
)

func TestCloseScopeClosesOnlyThatContext(t *testing.T) {
	r := New()
	a, _ := newAgentSocket(t)
	b, _ := newAgentSocket(t)
	r.Register("api-a", true, "a.example")
	r.SetConnection("api-a", a)
	r.Register("api-b", true, "b.example")
	r.SetConnection("api-b", b)
	if n := r.CloseScope("a.example"); n != 1 {
		t.Fatalf("closed %d connections, want 1", n)
	}
	if err := a.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := a.WriteMessage(1, []byte("x")); err == nil {
		t.Fatal("the connection is still open")
	}
	if err := b.WriteMessage(1, []byte("x")); err != nil {
		t.Fatalf("another context's connection was closed: %v", err)
	}
}
