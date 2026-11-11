package agentregistry

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	redisclient "github.com/redis/go-redis/v9"
)

func TestCapabilitiesFollowTheConnection(t *testing.T) {
	r := New()
	r.Register("old", false, "")
	r.Register("new", false, "", "vuln-inventory")
	r.SetConnection("new", newFakeConn())
	if r.Get("old").HasCapability("vuln-inventory") {
		t.Fatal("an agent that announced nothing has the capability")
	}
	if !r.Get("new").HasCapability("vuln-inventory") {
		t.Fatal("SetConnection dropped the announced capability")
	}
	r.Unregister("new")
	if r.Get("new").HasCapability("vuln-inventory") {
		t.Fatal("a disconnected agent still has the capability")
	}
	r.Register("new", false, "")
	if r.Get("new").HasCapability("vuln-inventory") {
		t.Fatal("a reconnect without the capability kept the old one")
	}
}

func TestCapabilitiesReachPeerPods(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redisclient.NewClient(&redisclient.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	a, b := New(), New()
	if err := a.EnableDistributed(context.Background(), client, "pod-a"); err != nil {
		t.Fatal(err)
	}
	if err := b.EnableDistributed(context.Background(), client, "pod-b"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	a.Register("agent", false, "", "vuln-inventory")
	a.SetConnection("agent", newFakeConn())

	deadline := time.Now().Add(3 * time.Second)
	for !b.Get("agent").HasCapability("vuln-inventory") {
		if time.Now().After(deadline) {
			t.Fatalf("peer pod never saw the capability: %+v", b.Get("agent"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := awaitPresenceField(t, client, "agent", "caps"); got != "vuln-inventory" {
		t.Fatalf("presence record caps = %q", got)
	}

	c := New()
	if err := c.EnableDistributed(context.Background(), client, "pod-c"); err != nil {
		t.Fatal(err)
	}
	if !c.Get("agent").HasCapability("vuln-inventory") {
		t.Fatalf("snapshot on a new pod lost the capability: %+v", c.Get("agent"))
	}
}
