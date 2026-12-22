package accountlink

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type moveFixture struct {
	*fixture
	installs map[string]string
	broken   map[string]bool
}

func newMoveFixture(t *testing.T) *moveFixture {
	f := &moveFixture{fixture: newFixture(t), installs: map[string]string{hostA: "ia", hostB: "ib"}, broken: map[string]bool{}}
	f.link(f.a, "u1")
	f.link(f.b, "u1")
	f.link(f.a, "gone")
	if err := f.st.DeleteLink(f.a, "gone"); err != nil {
		t.Fatal(err)
	}
	f.lic.cluster = "222"
	return f
}

func (f *moveFixture) run(m Move) (string, int) {
	f.t.Helper()
	var out strings.Builder
	m.Links, m.Out = f.s, &out
	m.Hosts = []string{hostA, hostB}
	m.Enter = func(ctx context.Context, host string) (context.Context, func(), error) {
		if f.broken[host] {
			return nil, nil, errors.New("the database cannot be opened")
		}
		return hostctx.WithEntry(ctx, &hostctx.Entry{Host: host}), func() {}, nil
	}
	m.InstallID = func(ctx context.Context) (string, error) { return f.installs[hostctx.TenantHostKey(ctx)], nil }
	failed, err := m.Run(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return out.String(), failed
}

func (f *moveFixture) state(ctx context.Context) store.AccountLinkServer {
	srv, err := f.st.Server(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	return *srv
}

func (f *moveFixture) snapshot() string {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	var b strings.Builder
	for _, h := range []string{hostA, hostB} {
		c := f.st.ctxs[h]
		fmt.Fprintf(&b, "%+v|%d|%d|%d\n", c.server, len(c.links), len(c.outbox), len(c.audits))
	}
	return b.String() + f.redis.Dump()
}

func lineOf(out, host string) string {
	for l := range strings.Lines(out) {
		if strings.HasPrefix(l, host) {
			return l
		}
	}
	return ""
}

func TestMoveWithoutApplyChangesNothing(t *testing.T) {
	f := newMoveFixture(t)
	before, calls := f.snapshot(), f.portal.Total()
	for _, m := range []Move{{}, {From: "111"}, {Only: hostA}, {From: "999"}} {
		out, failed := f.run(m)
		if failed != 0 || !strings.Contains(out, "Nothing was changed.") {
			t.Errorf("failed %d\n%s", failed, out)
		}
	}
	if f.snapshot() != before || f.portal.Total() != calls {
		t.Error("a run without --apply changed something")
	}
	out, _ := f.run(Move{})
	if l := lineOf(out, hostA); !reflect.DeepEqual(strings.Fields(l), []string{hostA, "active", "111", "222", "would", "be", "moved"}) {
		t.Errorf("line %q", l)
	}
	if _, err := (Move{Links: f.s, Apply: true}).Run(context.Background()); err == nil {
		t.Error("--apply without --from was accepted")
	}
}

func TestACopiedContextStaysCopiedUntilItIsMoved(t *testing.T) {
	f := newMoveFixture(t)
	calls := f.portal.Total()
	for range 3 {
		if _, err := f.s.Sweep(f.a); err != nil {
			t.Fatal(err)
		}
		if st, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}}); err != nil || st.Server.Status != store.AccountLinkCopied {
			t.Fatalf("status %+v, %v", st, err)
		}
		f.s = f.process(f.s.redis.Default)
	}
	if f.portal.Total() != calls {
		t.Error("a copied context made a call")
	}
	out, failed := f.run(Move{Only: hostA, From: "111", Apply: true})
	if failed != 0 || !strings.Contains(lineOf(out, hostA), "moved") {
		t.Fatalf("failed %d\n%s", failed, out)
	}
	if srv := f.state(f.a); srv.Status != store.AccountLinkNone || srv.ClusterID != "222" || srv.ClientID != "" || srv.ClientSecretEnc != "" {
		t.Errorf("server %+v", srv)
	}
	if f.portal.Total() != calls {
		t.Error("the command made a call")
	}
}

func TestMovedContextRegistersAndLinksAgain(t *testing.T) {
	for name, visit := range map[string]func(*moveFixture) error{
		"sweep": func(f *moveFixture) error { _, err := f.s.Sweep(f.a); return err },
		"billing page": func(f *moveFixture) error {
			_, err := f.status(f.a, Viewer{UserID: "u1", Uses: Uses{Billing: true}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMoveFixture(t)
			f.s.pause(f.a, keyRegister, refusalPause)
			before, registered := f.state(f.a), f.portal.Count("/servers")
			if out, failed := f.run(Move{From: "111", Apply: true}); failed != 0 {
				t.Fatal(out)
			}
			srv := f.state(f.a)
			if srv.Revision != before.Revision+1 || f.row(f.a, "u1") != nil || f.s.OutboxDue(f.a) || f.auditCount(f.a, eventServerMoved) != 1 || f.auditCount(f.a, eventServerCopied) != 0 {
				t.Errorf("server %+v", srv)
			}
			if err := visit(f); err != nil {
				t.Fatal(err)
			}
			waitFor(t, func() bool { return f.state(f.a).Status == store.AccountLinkActive })
			if f.portal.Count("/servers") != registered+1 || f.state(f.a).ClientID == before.ClientID {
				t.Error("no new registration")
			}
			f.link(f.a, "u1")
			if _, err := f.s.Billing(f.a, f.who(f.a, "u1"), 1); err != nil {
				t.Error(err)
			}
			if err := f.s.Outbox(f.a); err != nil || f.portal.Count("/oauth/revoke") != 0 {
				t.Errorf("err %v, %d revocations sent for the old client", err, f.portal.Count("/oauth/revoke"))
			}
			after := f.snapshot()
			if out, failed := f.run(Move{From: "111", Apply: true}); failed != 0 || !strings.Contains(lineOf(out, hostA), "already on this cluster") || f.snapshot() != after {
				t.Errorf("a second run changed something\n%s", out)
			}
		})
	}
}

func TestMoveSkipsWhatDoesNotQualify(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*moveFixture)
		from string
		want string
	}{
		"wrong --from":         {func(*moveFixture) {}, "999", "is not the one in --from"},
		"unreadable cluster":   {func(f *moveFixture) { f.lic.cluster = "" }, "111", "cannot be read"},
		"unchanged cluster":    {func(f *moveFixture) { f.lic.cluster = "111" }, "111", "already on this cluster"},
		"never stored":         {func(f *moveFixture) { f.edit(f.a, func(c *memContext) { c.server.ClusterID = "" }) }, "111", "no cluster id is stored"},
		"test restore present": {func(f *moveFixture) { f.installs[hostB] = "ia" }, "111", "same install id as " + hostB},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMoveFixture(t)
			tc.edit(f)
			before := f.state(f.a)
			out, failed := f.run(Move{From: tc.from, Apply: true})
			if failed != 0 || !strings.Contains(lineOf(out, hostA), tc.want) || f.state(f.a) != before {
				t.Errorf("failed %d\n%s", failed, out)
			}
		})
	}
}

func TestMoveBesideATestRestore(t *testing.T) {
	f := newMoveFixture(t)
	f.installs[hostB] = "ia"
	before := f.snapshot()
	if out, _ := f.run(Move{From: "111", Apply: true}); f.snapshot() != before {
		t.Fatalf("--all touched one of them\n%s", out)
	}
	restore := f.state(f.b)
	if out, failed := f.run(Move{Only: hostA, From: "111", Apply: true}); failed != 0 || !strings.Contains(out, "same install id as "+hostB) {
		t.Fatal(out)
	}
	if f.state(f.a).ClusterID != "222" || f.state(f.b) != restore {
		t.Error("--context must move only the one it names")
	}
}

func TestAnUnreadableContextStopsAllFromMoving(t *testing.T) {
	f := newMoveFixture(t)
	f.broken[hostA] = true
	before := f.snapshot()
	out, failed := f.run(Move{From: "111", Apply: true})
	if failed == 0 || f.snapshot() != before {
		t.Errorf("failed %d, or something was written\n%s", failed, out)
	}
	if !strings.Contains(lineOf(out, hostA), "failed") || !strings.Contains(lineOf(out, hostB), "not moved") || !strings.Contains(out, "could not read "+hostA+".") || !strings.Contains(out, "Nothing was changed.") {
		t.Errorf("output\n%s", out)
	}
	out, failed = f.run(Move{From: "111"})
	if failed == 0 || !strings.Contains(lineOf(out, hostA), "failed") || !strings.Contains(lineOf(out, hostB), "would be moved") {
		t.Errorf("listing: failed %d\n%s", failed, out)
	}
	out, failed = f.run(Move{Only: hostB, From: "111", Apply: true})
	if failed != 0 || f.state(f.b).ClusterID != "222" || lineOf(out, hostA) != "" || !strings.Contains(out, "could not read "+hostA+".") {
		t.Errorf("--context: failed %d\n%s", failed, out)
	}
	if out, failed = f.run(Move{Only: hostA, From: "111", Apply: true}); failed != 1 {
		t.Errorf("the named context cannot be read: failed %d\n%s", failed, out)
	}
}

func TestOneFailingMoveDoesNotStopTheOthers(t *testing.T) {
	f := newMoveFixture(t)
	f.edit(f.a, func(c *memContext) { c.saveErr = errors.New("disk full") })
	out, failed := f.run(Move{From: "111", Apply: true})
	if failed != 1 || !strings.Contains(lineOf(out, hostA), "disk full") || f.state(f.b).ClusterID != "222" || !strings.Contains(out, "1 of 2 context(s) moved.") {
		t.Errorf("failed %d\n%s", failed, out)
	}
}

func TestMoveTakesTheServerLock(t *testing.T) {
	f := newMoveFixture(t)
	unlock, err := f.s.lock(f.a, keyLockServer)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	before := f.state(f.a)
	out, failed := f.run(Move{Only: hostA, From: "111", Apply: true})
	if failed != 1 || !strings.Contains(out, "lock is busy") || f.state(f.a) != before {
		t.Errorf("failed %d\n%s", failed, out)
	}
}
