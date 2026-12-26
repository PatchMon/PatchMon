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
	"syscall"
	"testing"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/config"
	"patchmon-agent/pkg/models"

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
	origStatus, origService, origRestored := currentStatus, statusFromService, statusRestored
	statusMu.Unlock()
	newStatusProcess(service)
	statusFilePath = filepath.Join(t.TempDir(), "status.json")
	cfgManager = config.New()
	cfgManager.GetConfig().PatchmonServer = "http://server.test"
	logger = logrus.New()
	logger.SetOutput(io.Discard)
	t.Cleanup(func() {
		statusMu.Lock()
		currentStatus, statusFromService, statusRestored = origStatus, origService, origRestored
		statusMu.Unlock()
		statusFilePath, cfgManager, logger = origPath, origCfg, origLogger
		wsPingPeriod, wsPongWait, statusHeartbeat = origPing, origPong, origBeat
	})
}

func newStatusProcess(service bool) {
	statusMu.Lock()
	defer statusMu.Unlock()
	currentStatus, statusFromService, statusRestored = agentStatus{}, service, false
}

func TestStatusOnlyOnMacOS(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("covers the other systems")
	}
	origPath, origAuto := statusFilePath, appStoreAutoUpdate
	t.Cleanup(func() { statusFilePath, appStoreAutoUpdate = origPath, origAuto })
	statusFilePath = filepath.Join(t.TempDir(), "status.json")
	appStoreAutoUpdate = func() (bool, bool) {
		t.Error("a macOS tool ran")
		return false, false
	}
	statusRecordCollection(&models.ReportPayload{Packages: []models.Package{{Name: "a"}}})
	statusRecordCompliance()
	statusRecordReport(nil)
	statusSetEnrolled(true, nil)
	statusSetConnected(true)
	statusSetConnected(false)
	statusRecordLinkDown(true, errConfigUnreadable)
	if _, err := os.Stat(statusFilePath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("status.json was written: %v", err)
	}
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
	cfgManager.SetConfigFile(filepath.Join(t.TempDir(), "config.yml"))
	stop := make(chan struct{})
	done := startMacOSStatus(stop)
	defer func() {
		close(stop)
		<-done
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
		if err := cfgManager.SetPatchmonServer("http://server.test"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStatusFirstConnectionOverdueAcrossRestarts(t *testing.T) {
	setupStatusTest(t, true)
	writeStatus(t, agentStatus{Enrolled: true, Connected: true})
	statusSetEnrolled(true, nil)
	storeAgentStatus(markConnectOverdue)
	st := mustReadStatus(t)
	if st.ConnectingSince == nil || st.DisconnectedSince != nil {
		t.Fatalf("connecting %v, disconnected %v right after the start", st.ConnectingSince, st.DisconnectedSince)
	}
	started := st.ConnectingSince.Add(-wsPongWait - time.Second)
	st.ConnectingSince = &started
	writeStatus(t, st)

	newStatusProcess(true)
	statusSetEnrolled(true, nil)
	storeAgentStatus(markConnectOverdue)
	st = mustReadStatus(t)
	if st.DisconnectedSince == nil || !st.DisconnectedSince.Equal(started) || st.ConnectionError == nil {
		t.Errorf("a restarting agent hides the outage: since %v, reason %v", st.DisconnectedSince, st.ConnectionError)
	}

	statusSetConnected(true)
	if st = mustReadStatus(t); st.ConnectingSince != nil || st.DisconnectedSince != nil || st.ConnectionError != nil {
		t.Errorf("connecting kept the old outage: %+v", st)
	}
}

func TestStatusUnreadableConfigKeepsTheOutageStart(t *testing.T) {
	setupStatusTest(t, true)
	cfgManager.GetConfig().PatchmonServer = ""
	writeStatus(t, agentStatus{Enrolled: true, Connected: true})
	var since time.Time
	for i := range 3 {
		newStatusProcess(true)
		statusSetEnrolled(true, nil)
		statusRecordLinkDown(false, errConfigUnreadable)
		st := mustReadStatus(t)
		if st.DisconnectedSince == nil || st.ConnectionError == nil || *st.ConnectionError != "The agent cannot read its settings file" {
			t.Fatalf("start %d: since %v, reason %v", i, st.DisconnectedSince, st.ConnectionError)
		}
		if i > 0 && !st.DisconnectedSince.Equal(since) {
			t.Errorf("start %d moved the outage start", i)
		}
		since = *st.DisconnectedSince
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
	writeStatus(t, agentStatus{Enrolled: true, LastReportAt: &reported, DisconnectedSince: &since})
	storeAgentStatus(markConnectOverdue)
	cfgManager.GetConfig().PatchmonServer = "http://other.test"
	statusSetEnrolled(true, nil)
	if st = mustReadStatus(t); st.LastReportAt != nil || st.DisconnectedSince != nil || !st.Enrolled {
		t.Errorf("the previous server's data was kept: %+v", st)
	}

	setupStatusTest(t, true)
	writeStatus(t, agentStatus{Enrolled: true, DisconnectedSince: &since})
	storeAgentStatus(markConnectOverdue)
	cfgManager.GetConfig().PatchmonServer = "http://other.test"
	storeAgentStatus(markConnectOverdue)
	if st = mustReadStatus(t); st.DisconnectedSince != nil || st.ConnectingSince == nil {
		t.Errorf("the move has no start time: %+v", st)
	}
}

func TestStatusFromOneOffReport(t *testing.T) {
	setupStatusTest(t, true)
	statusSetEnrolled(true, nil)
	statusSetConnected(true)
	updateAgentStatus(func(s *agentStatus) {
		s.PackageCounts, s.RebootRequired = statusPackageCounts{Total: 9, Outdated: 4}, true
	})
	beat := *mustReadStatus(t).UpdatedAt
	statusMu.Lock()
	service := currentStatus
	statusMu.Unlock()
	serviceBeat := func() {
		statusMu.Lock()
		oneOff := currentStatus
		currentStatus, statusFromService = service, true
		statusMu.Unlock()
		storeAgentStatus(markConnectOverdue)
		statusMu.Lock()
		service = currentStatus
		currentStatus, statusFromService = oneOff, false
		statusMu.Unlock()
	}

	newStatusProcess(false)
	statusRecordCollection(&models.ReportPayload{Packages: []models.Package{{Name: "a"}}})
	if st := mustReadStatus(t); !st.UpdatedAt.Equal(beat) || !st.Enrolled || !st.Connected {
		t.Errorf("a one-off command changed the service's state: %+v", st)
	}
	serviceBeat()
	statusRecordReport(nil)
	serviceBeat()
	st := mustReadStatus(t)
	if st.PackageCounts != (statusPackageCounts{Total: 1}) || st.RebootRequired || st.LastReportAt == nil {
		t.Errorf("the one-off report was lost: %+v", st)
	}
	if !st.Enrolled || !st.Connected || !st.UpdatedAt.After(beat) {
		t.Errorf("service state after the one-off report: %+v", st)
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
		"The connection to the server failed":              errors.New("status 500: <reply from the server>"),
		"The server refused this Mac under its licence":    fmt.Errorf("%w: next attempt", &client.LicenceRefusedError{Code: "x", Message: "<reply>"}),
	} {
		if got := linkDownReason(err); got != want {
			t.Errorf("%v: got %q, want %q", err, got, want)
		}
	}
}
