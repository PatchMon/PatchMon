package commands

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"

	"patchmon-agent/internal/client"

	"github.com/gorilla/websocket"
)

const (
	macOSWSPingPeriod = 15 * time.Second
	macOSWSPongWait   = 45 * time.Second
)

// statusHeartbeat must stay well below HeartbeatMonitor.limit in the menu-bar app.
var statusHeartbeat = 15 * time.Second

// Guarded by statusMu.
var (
	statusFromService bool
	statusRestored    bool
)

var errConfigUnreadable = errors.New("the agent cannot read its settings file")

// startMacOSStatus shortens the WebSocket liveness timing and keeps updated_at
// in status.json fresh until stopCh closes. The returned channel closes when
// the heartbeat has ended.
func startMacOSStatus(stopCh <-chan struct{}) <-chan struct{} {
	wsPingPeriod, wsPongWait = macOSWSPingPeriod, macOSWSPongWait
	statusMu.Lock()
	statusFromService = true
	statusMu.Unlock()
	updateAgentStatus(markConnectOverdue)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(statusHeartbeat)
		defer t.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-t.C:
				storeAgentStatus(markConnectOverdue)
			}
		}
	}()
	return done
}

// markConnectOverdue starts the outage when the agent has not reached the
// server in time, before any attempt has failed.
func markConnectOverdue(s *agentStatus) {
	if s.Connected || s.DisconnectedSince != nil || s.ConnectingSince == nil || time.Since(*s.ConnectingSince) < wsPongWait {
		return
	}
	s.DisconnectedSince = s.ConnectingSince
	if s.ConnectionError == nil {
		reason := "The server has not answered yet"
		s.ConnectionError = &reason
	}
}

func sameServer(a, b string) bool { return a == "" || b == "" || a == b }

func readStatusFile(path string) (agentStatus, bool) {
	var st agentStatus
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &st) != nil {
		return agentStatus{}, false
	}
	return st, true
}

// mergeStatusFile combines the file with this process's view. The service owns
// the file and takes over only a newer report; a one-off command changes only
// the report.
func mergeStatusFile(cur, file agentStatus, service, restored bool) agentStatus {
	switch {
	case !restored && service:
		if file.Connected {
			file.ConnectingSince, file.DisconnectedSince, file.ConnectionError = nil, nil, nil
		}
		file.Connected = false
		return file
	case !restored:
		return file
	case !service:
		return withReport(file, cur)
	case file.LastReportAt != nil && (cur.LastReportAt == nil || file.LastReportAt.After(*cur.LastReportAt)):
		return withReport(cur, file)
	}
	return cur
}

func withReport(s, report agentStatus) agentStatus {
	s.LastReportAt, s.LastError = report.LastReportAt, report.LastError
	s.PackageCounts, s.RebootRequired = report.PackageCounts, report.RebootRequired
	s.Docker, s.AppStore, s.Compliance = report.Docker, report.AppStore, report.Compliance
	return s
}

func statusSetConnected(connected bool) {
	updateAgentStatus(func(s *agentStatus) {
		s.Connected = connected
		s.ConnectingSince = nil
		if connected {
			s.DisconnectedSince, s.ConnectionError = nil, nil
			return
		}
		now := time.Now().UTC()
		s.DisconnectedSince = &now
	})
}

// statusRecordLinkDown stores why the last connection attempt or session ended.
func statusRecordLinkDown(wasConnected bool, err error) {
	if runtime.GOOS != "darwin" {
		return
	}
	since := time.Now().UTC()
	silent := wasConnected && isTimeout(err)
	if silent {
		since = since.Add(-wsPongWait)
	}
	reason := linkDownReason(err)
	updateAgentStatus(func(s *agentStatus) {
		switch {
		case silent:
			s.DisconnectedSince = &since
		case s.DisconnectedSince == nil && s.ConnectingSince != nil:
			s.DisconnectedSince = s.ConnectingSince
		case s.DisconnectedSince == nil:
			s.DisconnectedSince = &since
		}
		s.ConnectionError = &reason
	})
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func isAny(err error, targets ...error) bool {
	for _, t := range targets {
		if errors.Is(err, t) {
			return true
		}
	}
	return false
}

// linkDownReason returns only fixed sentences: status.json is world-readable and
// an error can quote the server's reply.
func linkDownReason(err error) string {
	var (
		dnsErr   *net.DNSError
		certErr  *tls.CertificateVerificationError
		closeErr *websocket.CloseError
		licence  *client.LicenceRefusedError
	)
	switch {
	case err == nil:
		return "No server address is configured"
	case errors.Is(err, errConfigUnreadable):
		return "The agent cannot read its settings file"
	case errors.As(err, &licence):
		return "The server refused this Mac under its licence"
	case errors.Is(err, websocket.ErrBadHandshake):
		text := strings.TrimSuffix(err.Error(), ": "+websocket.ErrBadHandshake.Error())
		return strings.ToUpper(text[:1]) + text[1:]
	case errors.As(err, &dnsErr):
		return "The server's name could not be looked up"
	case errors.As(err, &certErr):
		return "The server's certificate is not trusted"
	case isAny(err, syscall.ECONNREFUSED):
		return "The server is not accepting connections"
	case isAny(err, syscall.ENETUNREACH, syscall.EHOSTUNREACH, syscall.ENETDOWN, syscall.EADDRNOTAVAIL):
		return "This Mac has no network route to the server"
	case isTimeout(err):
		return "The server does not answer"
	case errors.As(err, &closeErr), isAny(err, io.EOF, io.ErrUnexpectedEOF, syscall.ECONNRESET, syscall.EPIPE, net.ErrClosed):
		return "The connection to the server was closed"
	}
	return "The connection to the server failed"
}
