package commands

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"patchmon-agent/internal/config"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

func setupStatusTest(t *testing.T, service bool) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("status.json is macOS-only")
	}
	origPath, origCfg, origLogger := statusFilePath, cfgManager, logger
	origPing, origPong, origBeat := wsPingPeriod, wsPongWait, statusHeartbeat
	statusMu.Lock()
	origStatus, origService, origRestored, origSince := currentStatus, statusFromService, statusRestored, connectingSince
	currentStatus, statusFromService, statusRestored, connectingSince = agentStatus{}, service, false, time.Time{}
	statusMu.Unlock()
	statusFilePath = filepath.Join(t.TempDir(), "status.json")
	cfgManager = config.New()
	cfgManager.GetConfig().PatchmonServer = "http://server.test"
	logger = logrus.New()
	logger.SetOutput(io.Discard)
	t.Cleanup(func() {
		statusMu.Lock()
		currentStatus, statusFromService, statusRestored, connectingSince = origStatus, origService, origRestored, origSince
		statusMu.Unlock()
		statusFilePath, cfgManager, logger = origPath, origCfg, origLogger
		wsPingPeriod, wsPongWait, statusHeartbeat = origPing, origPong, origBeat
	})
}

func mustReadStatus(t *testing.T) agentStatus {
	t.Helper()
	st, ok := readStatusFile(statusFilePath)
	if !ok {
		t.Fatal("status.json missing or unreadable")
	}
	return st
}

func writeStatus(t *testing.T, st agentStatus) {
	t.Helper()
	st.ServerURL = "http://server.test"
	if err := writeStatusFile(statusFilePath, st); err != nil {
		t.Fatal(err)
	}
}

func TestStatusSilentServerIsDatedFromTheLastAnswer(t *testing.T) {
	setupStatusTest(t, true)
	wsPongWait = 200 * time.Millisecond
	conn := newWSTestClient(t, func(_ *websocket.Conn, stop <-chan struct{}) { <-stop })
	configureWSDeadlines(conn)
	statusSetConnected(true)
	lastAnswer := time.Now()
	_, err := readWSMessage(conn)
	if err == nil {
		t.Fatal("a silent server was not noticed")
	}
	statusSetConnected(false)
	statusRecordLinkDown(true, err)

	st := mustReadStatus(t)
	if st.Connected {
		t.Error("still connected")
	}
	if st.ConnectionError == nil || *st.ConnectionError != "The server does not answer" {
		t.Errorf("connection_error = %v", st.ConnectionError)
	}
	if st.DisconnectedSince == nil || st.DisconnectedSince.Sub(lastAnswer).Abs() > 150*time.Millisecond {
		t.Errorf("disconnected_since = %v, last answer %v", st.DisconnectedSince, lastAnswer)
	}

	since := *st.DisconnectedSince
	statusRecordLinkDown(false, syscall.ECONNREFUSED)
	if st = mustReadStatus(t); !st.DisconnectedSince.Equal(since) {
		t.Error("a failed retry moved disconnected_since")
	}
	statusSetConnected(true)
	if st = mustReadStatus(t); st.DisconnectedSince != nil || st.ConnectionError != nil {
		t.Error("reconnecting kept the old outage")
	}
}

func TestStartMacOSStatus(t *testing.T) {
	setupStatusTest(t, false)
	statusHeartbeat = 20 * time.Millisecond
	stop := make(chan struct{})
	startMacOSStatus(stop)
	defer func() {
		close(stop)
		time.Sleep(3 * statusHeartbeat)
	}()
	if wsPongWait > time.Minute || wsPongWait < 2*wsPingPeriod {
		t.Errorf("ping %v, pong wait %v", wsPingPeriod, wsPongWait)
	}
	first := mustReadStatus(t).UpdatedAt
	if first == nil {
		t.Fatal("no updated_at")
	}
	deadline := time.Now().Add(5 * time.Second)
	for !mustReadStatus(t).UpdatedAt.After(*first) {
		if time.Now().After(deadline) {
			t.Fatal("updated_at does not move")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStatusOverdueFirstConnection(t *testing.T) {
	setupStatusTest(t, true)
	updateAgentStatus(markConnectOverdue)
	statusSetEnrolled(true, nil)
	updateAgentStatus(markConnectOverdue)
	if st := mustReadStatus(t); st.DisconnectedSince != nil {
		t.Fatal("overdue before the limit")
	}
	started := time.Now().Add(-wsPongWait - time.Second)
	statusMu.Lock()
	connectingSince = started
	statusMu.Unlock()
	updateAgentStatus(markConnectOverdue)
	if st := mustReadStatus(t); st.DisconnectedSince == nil || !st.DisconnectedSince.Equal(started) {
		t.Errorf("disconnected_since = %v, want %v", st.DisconnectedSince, started)
	}
}

func TestStatusSurvivesARestart(t *testing.T) {
	reported := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	since := reported.Add(10 * time.Minute)
	reason := "The server does not answer"

	setupStatusTest(t, true)
	writeStatus(t, agentStatus{Enrolled: true, DisconnectedSince: &since, ConnectionError: &reason, LastReportAt: &reported, PackageCounts: statusPackageCounts{Total: 9}})
	statusSetEnrolled(true, nil)
	st := mustReadStatus(t)
	if st.LastReportAt == nil || !st.LastReportAt.Equal(reported) || st.PackageCounts.Total != 9 {
		t.Errorf("last report lost: %+v", st)
	}
	if st.DisconnectedSince == nil || !st.DisconnectedSince.Equal(since) {
		t.Errorf("outage start lost: %v", st.DisconnectedSince)
	}

	setupStatusTest(t, true)
	writeStatus(t, agentStatus{Enrolled: true, Connected: true})
	statusSetEnrolled(true, nil)
	if st = mustReadStatus(t); st.Connected || st.DisconnectedSince != nil {
		t.Errorf("a new process claims the old connection: %+v", st)
	}

	setupStatusTest(t, true)
	writeStatus(t, agentStatus{Enrolled: true, LastReportAt: &reported})
	cfgManager.GetConfig().PatchmonServer = "http://other.test"
	statusSetEnrolled(true, nil)
	if st = mustReadStatus(t); st.LastReportAt != nil {
		t.Error("a report to the previous server was kept")
	}
}

func TestStatusFromOneOffCommand(t *testing.T) {
	setupStatusTest(t, false)
	beat := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	writeStatus(t, agentStatus{Enrolled: true, Connected: true, UpdatedAt: &beat})
	statusRecordReport(nil)
	st := mustReadStatus(t)
	if !st.Enrolled || !st.Connected || st.LastReportAt == nil {
		t.Errorf("a one-off report replaced the service's state: %+v", st)
	}
	if !st.UpdatedAt.Equal(beat) {
		t.Error("a one-off command refreshed the service's heartbeat")
	}

	statusMu.Lock()
	currentStatus, statusFromService, statusRestored = agentStatus{Enrolled: true, Connected: true}, true, true
	statusMu.Unlock()
	updateAgentStatus(func(*agentStatus) {})
	if got := mustReadStatus(t).LastReportAt; got == nil || !got.Equal(*st.LastReportAt) {
		t.Error("the service dropped the one-off report")
	}
}

func TestLinkDownReason(t *testing.T) {
	dial := func(err error) error {
		return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", err)}
	}
	for want, err := range map[string]error{
		"No server address is configured":                  nil,
		"The server's name could not be looked up":         &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "x", IsNotFound: true}},
		"The server's certificate is not trusted":          &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}},
		"The server is not accepting connections":          dial(syscall.ECONNREFUSED),
		"This Mac has no network route to the server":      dial(syscall.ENETUNREACH),
		"The server does not answer":                       &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded},
		"The connection to the server was closed":          &websocket.CloseError{Code: websocket.CloseAbnormalClosure},
		"Server rejected the agent credentials (HTTP 401)": wsDialError(&http.Response{StatusCode: 401}, websocket.ErrBadHandshake),
		"Server temporarily unavailable (HTTP 503)":        wsDialError(&http.Response{StatusCode: 503}, websocket.ErrBadHandshake),
		"Something else":                                   errors.New("something else"),
	} {
		if got := linkDownReason(err); got != want {
			t.Errorf("%v: got %q, want %q", err, got, want)
		}
	}
	if got := linkDownReason(fmt.Errorf("a\nb")); strings.Contains(got, "\n") {
		t.Errorf("line break kept: %q", got)
	}
}
