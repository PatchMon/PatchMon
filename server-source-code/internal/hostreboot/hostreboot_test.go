package hostreboot

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type fakeHosts struct {
	active bool
	err    error
}

func (f fakeHosts) HasActivePatchRun(context.Context, string) (bool, error) { return f.active, f.err }

type fakeAgent struct {
	offline bool
	err     error
	sent    []map[string]any
	reply   func(requestID string)
}

func (f *fakeAgent) IsConnected(string) bool { return !f.offline }
func (f *fakeAgent) SendJSON(_ string, v any) error {
	m := v.(map[string]any)
	f.sent = append(f.sent, m)
	if f.err == nil && f.reply != nil {
		f.reply(m["request_id"].(string))
	}
	return f.err
}

func TestRequest(t *testing.T) {
	yes, no := true, false
	ack := func(apiID, body string) func(*Service, string) {
		return func(s *Service, id string) {
			s.HandleAgentResult(context.Background(), apiID, []byte(strings.ReplaceAll(body, "ID", id)))
		}
	}
	cases := []struct {
		name  string
		needs *bool
		hosts fakeHosts
		agent fakeAgent
		reply func(*Service, string)
		want  Code
		sent  int
	}{
		{"scheduled", &yes, fakeHosts{}, fakeAgent{}, ack("a", `{"request_id":"ID","ok":true}`), CodeScheduled, 1},
		{"agent refuses", &yes, fakeHosts{}, fakeAgent{}, ack("a", `{"request_id":"ID","ok":false,"error":"busy"}`), CodeRefused, 1},
		{"old agent stays silent", &yes, fakeHosts{}, fakeAgent{}, nil, CodeNoResponse, 1},
		{"another agent answers", &yes, fakeHosts{}, fakeAgent{}, ack("b", `{"request_id":"ID","ok":true}`), CodeNoResponse, 1},
		{"malformed id", &yes, fakeHosts{}, fakeAgent{}, ack("a", `{"request_id":"xID","ok":true}`), CodeNoResponse, 1},
		{"not needed", &no, fakeHosts{}, fakeAgent{}, nil, CodeNotNeeded, 0},
		{"never reported", nil, fakeHosts{}, fakeAgent{}, nil, CodeNotNeeded, 0},
		{"patching", &yes, fakeHosts{active: true}, fakeAgent{}, nil, CodePatchRunning, 0},
		{"patch check fails", &yes, fakeHosts{err: errors.New("db")}, fakeAgent{}, nil, CodeError, 0},
		{"offline", &yes, fakeHosts{}, fakeAgent{offline: true}, nil, CodeNotConnected, 0},
		{"send fails", &yes, fakeHosts{}, fakeAgent{err: errors.New("gone")}, nil, CodeNotConnected, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = rc.Close() })
			agent := tc.agent
			s := New(tc.hosts, &agent, store.NewIntegrationStatusStore(&hostctx.RedisResolver{Default: rc})).WithAckWait(300 * time.Millisecond)
			s.ackPoll = 10 * time.Millisecond
			if tc.reply != nil {
				agent.reply = func(id string) { tc.reply(s, id) }
			}
			got := s.Request(context.Background(), &models.Host{ID: "h", ApiID: "a", NeedsReboot: tc.needs}, 5, "why")
			if got.Code != tc.want || got.Message == "" || len(agent.sent) != tc.sent {
				t.Fatalf("got %+v with %d sent, want %s with %d", got, len(agent.sent), tc.want, tc.sent)
			}
			if tc.name == "agent refuses" && got.Message != "busy" {
				t.Fatalf("message %q", got.Message)
			}
			if tc.sent == 1 && (agent.sent[0]["type"] != "reboot_host" || agent.sent[0]["reboot_delay_minutes"] != 5 || agent.sent[0]["reboot_reason"] != "why") {
				t.Fatalf("sent %v", agent.sent[0])
			}
			if tc.name == "malformed id" && len(mr.Keys()) != 0 {
				t.Fatalf("stored %v", mr.Keys())
			}
			for _, k := range mr.Keys() {
				if mr.TTL(k) <= 0 {
					t.Fatalf("%s never expires", k)
				}
			}
		})
	}
}

func TestRequestBlockedHost(t *testing.T) {
	yes := true
	agent := &fakeAgent{}
	// No acks and a failing hosts check: a blocked host must be refused before either.
	s := New(fakeHosts{err: errors.New("db")}, agent, nil).WithBlockedHosts([]string{"ABC"})
	if got := s.Request(context.Background(), &models.Host{ID: "abc", ApiID: "a", NeedsReboot: &yes}, 5, "why"); got.Code != CodeBlocked || len(agent.sent) != 0 {
		t.Fatalf("got %+v with %d sent", got, len(agent.sent))
	}
	if got := s.Request(context.Background(), &models.Host{ID: "abd", ApiID: "a", NeedsReboot: &yes}, 5, "why"); got.Code == CodeBlocked {
		t.Fatal("a host that is not listed was blocked")
	}
}

func TestCleanReason(t *testing.T) {
	if got := CleanReason("a\x1b[2J\nb\u202e\xff"); got != "a [2J b" {
		t.Fatalf("%q", got)
	}
	if CleanReason(" \n") != defaultReason {
		t.Fatal("an empty reason needs the default")
	}
	if got := CleanReason(strings.Repeat("é", 500)); !utf8.ValidString(got) || utf8.RuneCountInString(got) != MaxReasonLength {
		t.Fatalf("%d", utf8.RuneCountInString(got))
	}
}

func TestValidDelay(t *testing.T) {
	if d, err := ValidDelay(nil); err != nil || d != DefaultDelayMinutes {
		t.Fatal(d, err)
	}
	for d, ok := range map[int]bool{-1: false, 0: false, 1: true, 60: true, 61: false} {
		if _, err := ValidDelay(&d); (err == nil) != ok {
			t.Fatalf("%d: %v", d, err)
		}
	}
}
