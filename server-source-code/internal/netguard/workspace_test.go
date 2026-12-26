package netguard

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
)

type kindCase struct {
	name      string
	ctx       context.Context
	workspace bool
}

// inEveryKind runs check as a plain install and in a Cloud context, then on a server with workspaces.
func inEveryKind(t *testing.T, check func(t *testing.T, k kindCase)) {
	t.Helper()
	bg := context.Background()
	entry := hostctx.WithEntry(bg, &hostctx.Entry{ID: "a", Host: "acme.example.test"})
	run := func(cases ...kindCase) {
		for _, k := range cases {
			t.Run(k.name, func(t *testing.T) { check(t, k) })
		}
	}
	run(kindCase{"plain", bg, false}, kindCase{"cloud", entry, false})
	ws := hostctxtest.Workspaces(t, hostctxtest.NewSource(), nil)
	run(kindCase{"main", hostctx.WithMain(bg, ws), false}, kindCase{"workspace", entry, true}, kindCase{"not marked", bg, true})
}

func TestAWorkspaceReachesOnlyPublicAddresses(t *testing.T) {
	t.Cleanup(func() { Configure(false, true) })
	const private, loopback, never, public = "private", "loopback", "never", "public"
	addresses := map[string]string{
		"10.0.0.5": private, "172.16.3.4": private, "192.168.1.10": private, "100.64.0.9": private, "fd00::1": private, "::ffff:10.0.0.5": private, "64:ff9b::a00:5": private,
		"127.0.0.1": loopback, "::1": loopback, "::ffff:127.0.0.1": loopback,
		"169.254.169.254": never, "fe80::1": never, "0.0.0.0": never, "fd00:ec2::254": never,
		"93.184.216.34": public, "2606:2800:220:1:248:1893:25c8:1946": public,
	}
	inEveryKind(t, func(t *testing.T, k kindCase) {
		for _, block := range []bool{false, true} {
			Configure(block, k.name == "cloud")
			for addr, what := range addresses {
				open := map[string]bool{public: true, private: !block && !k.workspace}
				mail, deployment := open[what], open[what]
				if what == loopback && !block && !k.workspace {
					mail, deployment = k.name != "cloud", true
				}
				address := net.JoinHostPort(addr, "25")
				hop := &http.Request{URL: &url.URL{Scheme: "http", Host: address}}
				for name, got := range map[string]struct {
					err  error
					want bool
				}{
					"webhook URL":         {ValidateOutboundURL(k.ctx, "http://"+address+"/hook"), open[what]},
					"host":                {ValidateOutboundHost(k.ctx, addr), open[what]},
					"webhook redirect":    {GuardedClient(k.ctx, time.Second).CheckRedirect(hop, nil), open[what]},
					"webhook connection":  {GuardedClient(k.ctx, time.Second).Transport.(*proxyChecked).refused(address), open[what]},
					"mail server":         {ValidateMailServer(k.ctx, addr, 25), mail},
					"mail connection":     {MailDialer(k.ctx, time.Second).Control("tcp", address, nil), mail},
					"SSH connection":      {DeploymentDialer(k.ctx, time.Second).Control("tcp", address, nil), deployment},
					"provider connection": {DeploymentClient(k.ctx).Transport.(*proxyChecked).refused(address), deployment},
				} {
					if (got.err == nil) != got.want || got.err != nil && !errors.Is(got.err, ErrBlockedAddress) {
						t.Errorf("private refused %v, %s to %s (%s): %v", block, name, addr, what, got.err)
					}
				}
			}
		}
	})
}

// refused is the check a new connection of t goes through.
func (t *proxyChecked) refused(address string) error { return guard(t.refuse...)("tcp", address, nil) }

func TestAWorkspaceDoesNotUseMainsConnections(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits++; w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	get := func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := DeploymentClient(ctx).Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	Configure(false, false)
	defer Configure(false, true)
	inEveryKind(t, func(t *testing.T, k kindCase) {
		before := hits
		err := get(k.ctx)
		if k.workspace {
			if !errors.Is(err, ErrBlockedAddress) || hits != before {
				t.Errorf("%v, %d requests", err, hits-before)
			}
		} else if err != nil || hits != before+1 {
			t.Errorf("%v, %d requests", err, hits-before)
		}
	})
}

// answerDNS makes every name resolve to address until the test ends.
func answerDNS(t *testing.T, address string) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			end := 12
			for end < n && buf[end] != 0 {
				end += int(buf[end]) + 1
			}
			question := buf[12 : end+5]
			reply := append([]byte{buf[0], buf[1], 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0}, question...)
			if binary.BigEndian.Uint16(question[len(question)-4:]) == 1 {
				reply[7] = 1
				reply = append(reply, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4)
				reply = append(reply, net.ParseIP(address).To4()...)
			}
			_, _ = pc.WriteTo(reply, from)
		}
	}()
	old := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", pc.LocalAddr().String())
	}}
	t.Cleanup(func() { net.DefaultResolver = old; _ = pc.Close() })
}

func TestNamesOfPrivateAddresses(t *testing.T) {
	Configure(false, false)
	defer Configure(false, true)
	t.Run("before saving", func(t *testing.T) {
		answerDNS(t, "10.0.0.5")
		inEveryKind(t, func(t *testing.T, k kindCase) {
			for name, err := range map[string]error{"webhook": ValidateOutboundURL(k.ctx, "https://intranet.example.test/hook"), "mail": ValidateMailServer(k.ctx, "intranet.example.test", 587)} {
				if (err == nil) == k.workspace || err != nil && !errors.Is(err, ErrBlockedAddress) {
					t.Errorf("%s: %v", name, err)
				}
			}
		})
	})
	t.Run("when connecting", func(t *testing.T) {
		answerDNS(t, "127.0.0.1")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
		defer srv.Close()
		target := strings.Replace(srv.URL, "127.0.0.1", "intranet.example.test", 1)
		inEveryKind(t, func(t *testing.T, k kindCase) {
			resp, err := DeploymentClient(k.ctx).Get(target)
			if err == nil {
				_ = resp.Body.Close()
			}
			if (err == nil) == k.workspace || err != nil && !errors.Is(err, ErrBlockedAddress) {
				t.Errorf("provider: %v", err)
			}
			if resp, err := GuardedClient(k.ctx, 5*time.Second).Get(target); !errors.Is(err, ErrBlockedAddress) {
				if err == nil {
					_ = resp.Body.Close()
				}
				t.Errorf("webhook: %v", err)
			}
		})
	})
}
