package winbaseline

import (
	"context"
	"errors"
	"testing"
	"time"

	"patchmon-agent/internal/procgroup"

	"github.com/sirupsen/logrus"
)

type fakeReader map[string]func() (Value, error)

func (f fakeReader) Read(_ context.Context, c Check) (Value, error) {
	if fn, ok := f[c.Key]; ok {
		return fn()
	}
	return Value{Missing: true}, nil
}

func testScanner(role string, r Reader) *Scanner {
	expect := func(e Expr) map[string]Expr { return map[string]Expr{RoleMember: e, RoleWorkgroup: e} }
	reg := func(key string) Check { return Check{Kind: KindRegistry, Key: key, Value: "V", Type: "REG_DWORD"} }
	one := Expr{Op: OpEqual, Values: []string{"1"}}
	return &Scanner{
		logger: logrus.New(), now: time.Now, host: Host{OSYear: 2025, Role: role},
		newReader: func() Reader { return r },
		bundle: &Bundle{Source: "test", OS: 2025, Rules: []Rule{
			{ID: "good", Check: reg("good"), Expect: expect(one)},
			{ID: "bad", Check: reg("bad"), Expect: expect(one)},
			{ID: "unset", Check: reg("unset"), Expect: expect(one)},
			{ID: "denied", Check: reg("denied"), Expect: expect(one)},
			{ID: "wrongtype", Check: reg("wrongtype"), Expect: expect(one)},
			{ID: "guest", Check: reg("guest"), Expect: expect(one)},
			{ID: "later", Check: Check{Kind: KindUnsupported, Key: "x"}, Expect: expect(one)},
			{ID: "dconly", Check: reg("good"), Expect: map[string]Expr{RoleDomainController: one}},
		}},
	}
}

func TestRun(t *testing.T) {
	s := testScanner(RoleMember, fakeReader{
		"good":      func() (Value, error) { return IntValue(1), nil },
		"bad":       func() (Value, error) { return IntValue(0), nil },
		"denied":    func() (Value, error) { return IntValue(1), errors.New("access denied") },
		"guest":     func() (Value, error) { return TextValue("Gast"), errNotJudged },
		"wrongtype": func() (Value, error) { return Value{WrongType: "REG_SZ"}, nil },
	})
	scan, err := s.Run(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"good": "pass", "bad": "fail", "unset": "fail", "denied": "error", "wrongtype": "fail", "guest": "skip", "later": "skip"}
	if len(scan.Results) != len(want) {
		t.Fatalf("got %d results, want %d", len(scan.Results), len(want))
	}
	for _, r := range scan.Results {
		if r.Status != want[r.RuleID] {
			t.Errorf("%s: got %s, want %s", r.RuleID, r.Status, want[r.RuleID])
		}
		if (r.Status == "error" || r.Status == "skip") && r.Finding == "" {
			t.Errorf("%s: no finding", r.RuleID)
		}
	}
	if scan.Passed != 1 || scan.Failed != 3 || scan.Skipped != 2 || scan.Score != 20 {
		t.Errorf("got passed %d, failed %d, skipped %d, score %v", scan.Passed, scan.Failed, scan.Skipped, scan.Score)
	}
}

func TestRunRefuses(t *testing.T) {
	s := testScanner(RoleMember, fakeReader{})
	if _, err := s.Run(context.Background(), "level1_server"); !errors.Is(err, ErrUnknownProfile) {
		t.Errorf("unknown profile: got %v", err)
	}
	if _, err := testScanner("", fakeReader{}).Run(context.Background(), ""); err == nil {
		t.Error("a server without a role was scanned")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Run(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled scan: got %v", err)
	}
	s.stopping = func() bool { return true }
	if _, err := s.Run(context.Background(), ""); !errors.Is(err, procgroup.ErrStopping) {
		t.Errorf("stopping agent: got %v", err)
	}
	if _, err := unavailable(logrus.New(), "no").Run(context.Background(), ""); err == nil {
		t.Error("an unavailable scanner ran")
	}
}

func TestOneScanAtATime(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	s := testScanner(RoleMember, fakeReader{"good": func() (Value, error) {
		close(started)
		<-release
		return IntValue(1), nil
	}})
	first := make(chan error, 1)
	go func() {
		_, err := s.Run(context.Background(), "")
		first <- err
	}()
	<-started
	if _, err := testScanner(RoleMember, fakeReader{}).Run(context.Background(), ""); !errors.Is(err, ErrBusy) {
		t.Errorf("second scan: got %v", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Errorf("first scan: %v", err)
	}
	if _, err := testScanner(RoleMember, fakeReader{}).Run(context.Background(), ""); err != nil {
		t.Errorf("after the first scan: %v", err)
	}
}

func TestAccountNamesAreNotReported(t *testing.T) {
	r := Rule{ID: "admin", Check: Check{Kind: KindAccount, Key: AccountAdminName}}
	want := Expr{Op: OpNot, Args: []Expr{{Op: OpEqual, Values: []string{"Administrator"}}}}
	for name, status := range map[string]string{"secret-admin": "pass", "Administrator": "fail"} {
		res := evaluate(context.Background(), fakeReader{AccountAdminName: func() (Value, error) { return TextValue(name), nil }}, r, want)
		if res.Status != status || res.Actual == name || res.Actual == "" || res.Expected != "Renamed" {
			t.Errorf("%s: %+v", name, res)
		}
	}
}
