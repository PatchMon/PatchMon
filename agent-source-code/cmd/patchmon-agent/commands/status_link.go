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
	"unicode"
	"unicode/utf8"

	"patchmon-agent/internal/logutil"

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
	connectingSince   time.Time
)

// startMacOSStatus shortens the WebSocket liveness timing and keeps updated_at
// in status.json fresh until stopCh closes.
func startMacOSStatus(stopCh <-chan struct{}) {
	wsPingPeriod, wsPongWait = macOSWSPingPeriod, macOSWSPongWait
	statusMu.Lock()
	statusFromService = true
	statusMu.Unlock()
	beat := func() { updateAgentStatus(markConnectOverdue) }
	beat()
	go func() {
		t := time.NewTicker(statusHeartbeat)
		defer t.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-t.C:
				beat()
			}
		}
	}()
}

// markConnectOverdue starts the outage when a new process has not reached the
// server in time, before any attempt has failed.
func markConnectOverdue(s *agentStatus) {
	if s.Connected || s.DisconnectedSince != nil || connectingSince.IsZero() || time.Since(connectingSince) < wsPongWait {
		return
	}
	since := connectingSince.UTC()
	s.DisconnectedSince = &since
}

func readStatusFile(path string) (agentStatus, bool) {
	var st agentStatus
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &st) != nil {
		return agentStatus{}, false
	}
	return st, true
}

// mergeStatusFile combines the file with this process's view. The service owns
// the file and takes over only a newer report; a one-off command builds on what
// the service wrote.
func mergeStatusFile(cur, file agentStatus, service, restored bool) agentStatus {
	switch {
	case !service:
		return file
	case !restored:
		if file.Connected {
			file.DisconnectedSince, file.ConnectionError = nil, nil
		}
		file.Connected = false
		return file
	case file.LastReportAt != nil && (cur.LastReportAt == nil || file.LastReportAt.After(*cur.LastReportAt)):
		cur.LastReportAt, cur.LastError = file.LastReportAt, nil
	}
	return cur
}

func statusSetConnected(connected bool) {
	updateAgentStatus(func(s *agentStatus) {
		s.Connected = connected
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
		if silent || s.DisconnectedSince == nil {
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

func linkDownReason(err error) string {
	var (
		dnsErr   *net.DNSError
		certErr  *tls.CertificateVerificationError
		closeErr *websocket.CloseError
	)
	switch {
	case err == nil:
		return "No server address is configured"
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
	text := logutil.Sanitize(strings.TrimSuffix(err.Error(), ": "+websocket.ErrBadHandshake.Error()))
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}
