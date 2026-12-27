package privileged

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/logutil"

	"github.com/sirupsen/logrus"
)

// Exit codes the helper reports for requests it never ran.
const (
	ExitFailed       = 1
	ExitBadRequest   = 2
	ExitPolicy       = 3
	ExitBusy         = 4
	ExitUntrusted    = 5
	ExitCancelled    = 6
	ExitPeerRejected = 126
)

const (
	requestReadTimeout = 10 * time.Second
	eventWriteTimeout  = 30 * time.Second
	// MaxConcurrent bounds the requests the helper serves at once.
	MaxConcurrent = 8
)

// Server is the root helper's request loop.
type Server struct {
	Handler    Handler
	PolicyPath string
	// AllowUID decides which peers may send requests.
	AllowUID func(uid uint32) bool
	// PeerUID returns the connecting process's uid; defaults to SO_PEERCRED.
	PeerUID  func(net.Conn) (uint32, error)
	Logger   *logrus.Logger
	IdleExit time.Duration

	active   atomic.Int64
	lastDone atomic.Int64
	// rebooting admits one system.reboot at a time; it waits out its delay outside the request slots.
	rebooting atomic.Bool
	wg        sync.WaitGroup
	slots     chan struct{}
}

// Serve accepts connections until ctx ends or the helper has been idle for IdleExit.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.lastDone.Store(time.Now().UnixNano())
	s.slots = make(chan struct{}, MaxConcurrent)
	done := make(chan struct{})
	defer close(done)
	var idle atomic.Bool
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				_ = ln.Close()
				return
			case <-tick.C:
				if s.IdleExit > 0 && s.active.Load() == 0 &&
					time.Since(time.Unix(0, s.lastDone.Load())) >= s.IdleExit {
					idle.Store(true)
					_ = ln.Close()
					return
				}
			}
		}
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if idle.Load() || ctx.Err() != nil {
				s.wg.Wait()
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			s.wg.Wait()
			return err
		}
		s.active.Add(1)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() {
				s.lastDone.Store(time.Now().UnixNano())
				s.active.Add(-1)
			}()
			s.handle(conn)
		}()
	}
}

func (s *Server) log() *logrus.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	l := logrus.New()
	l.SetOutput(io.Discard)
	return l
}

func (s *Server) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	ew := &eventWriter{w: conn}
	log := s.log()
	var releaseSlot sync.Once
	release := func() { releaseSlot.Do(func() { <-s.slots }) }
	select {
	case s.slots <- struct{}{}:
		defer release()
	default:
		log.Warn("helper: refused connection, too many requests in flight")
		ew.exit(ExitBusy, "privileged helper is busy, retry shortly", nil)
		return
	}
	defer func() {
		if r := recover(); r != nil {
			log.WithField("panic", logutil.Sanitize(fmt.Sprint(r))).WithField("stack", logutil.Sanitize(string(debug.Stack()))).Error("helper: request panicked")
			ew.exit(ExitFailed, "privileged helper hit an internal error", nil)
		}
	}()

	peer := s.PeerUID
	if peer == nil {
		peer = peerUID
	}
	uid, err := peer(conn)
	if err != nil || s.AllowUID == nil || !s.AllowUID(uid) {
		fields := logrus.Fields{"uid": uid}
		if err != nil {
			fields["error"] = logutil.Sanitize(err.Error())
		}
		log.WithFields(fields).Warn("helper: refused connection from a peer that is not root or the agent user")
		ew.exit(ExitPeerRejected, "peer not permitted", nil)
		return
	}

	_ = conn.SetReadDeadline(time.Now().Add(requestReadTimeout))
	req, err := ReadRequest(conn)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		log.WithFields(logrus.Fields{"uid": uid, "error": logutil.Sanitize(err.Error())}).Warn("helper: rejected request")
		ew.exit(ExitBadRequest, err.Error(), nil)
		return
	}
	fields := requestFields(uid, req)

	policy, warnings := LoadPolicy(s.PolicyPath)
	for _, w := range warnings {
		log.Warn("helper: " + logutil.Sanitize(w))
	}
	if err := policy.Check(req); err != nil {
		log.WithFields(fields).WithField("error", logutil.Sanitize(err.Error())).Warn("helper: refused by host policy")
		ew.exit(ExitPolicy, err.Error(), nil)
		return
	}
	if req.Op == OpSystemReboot {
		if !s.rebooting.CompareAndSwap(false, true) {
			log.WithFields(fields).Warn("helper: refused a second pending reboot")
			ew.exit(ExitBusy, "a reboot is already pending on this host", nil)
			return
		}
		defer s.rebooting.Store(false)
		release()
	}
	log.WithFields(fields).Info("helper: request accepted")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		var b [1]byte
		_, _ = conn.Read(b[:])
		cancel()
	}()

	start := time.Now()
	grant := Grant{SecurityOnly: policy.Mode == ModeSecurityOnly, PolicyPath: s.PolicyPath}
	if req.Op == OpPkgPatch {
		grant.CleanupRefusal, grant.PurgeRefusal = CleanupVerdict(policy, req, true)
	}
	res, herr := s.Handler(ctx, req, grant, ew.stream(EventOut), ew.stream(EventErr))
	result, merr := marshalResult(res)
	if herr == nil && merr != nil {
		herr = merr
	}
	fields["elapsed"] = time.Since(start).Round(time.Millisecond).String()
	if herr != nil {
		code := ExitFailed
		var exitErr *exec.ExitError
		if errors.Is(herr, ErrUntrustedContent) {
			code = ExitUntrusted
		} else if errors.Is(herr, ErrRefusedByPolicy) {
			code = ExitPolicy
		} else if errors.Is(herr, ErrRebootCancelled) {
			code = ExitCancelled
		} else if errors.As(herr, &exitErr) && exitErr.ExitCode() > 0 {
			code = exitErr.ExitCode()
		}
		fields["exit_code"] = code
		log.WithFields(fields).WithField("error", logutil.Sanitize(herr.Error())).Warn("helper: request failed")
		ew.send(Event{T: EventExit, Code: code, Error: herr.Error(), Reason: hypervisor.CodeOf(herr, "")})
		return
	}
	fields["exit_code"] = 0
	log.WithFields(fields).Info("helper: request completed")
	ew.exit(0, "", result)
}

func requestFields(uid uint32, req *Request) logrus.Fields {
	f := logrus.Fields{"uid": uid, "op": req.Op}
	add := func(k, v string) {
		if v != "" {
			f[k] = logutil.Sanitize(v)
		}
	}
	add("manager", req.Manager)
	add("kind", req.Kind)
	add("scanner", req.Scanner)
	add("profile", req.Profile)
	add("rule", req.Rule)
	add("file", req.File)
	add("version", req.Version)
	if req.Signature != "" {
		f["signed"] = true
	}
	if len(req.Packages) > 0 {
		f["packages"] = logutil.Sanitize(strings.Join(req.Packages, " "))
	}
	if req.DryRun {
		f["dry_run"] = true
	}
	if req.Remediate {
		f["remediate"] = true
	}
	if req.Guest != nil {
		add("guest", req.Guest.Kind+" "+req.Guest.ExternalID)
	}
	if req.Snapshot != nil {
		add("snapshot", req.Snapshot.Name)
	}
	if req.Op == OpSystemReboot {
		f["delay_seconds"] = req.DelaySeconds
	}
	return f
}

type eventWriter struct {
	mu sync.Mutex
	w  net.Conn
}

func (e *eventWriter) send(ev Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	_ = e.w.SetWriteDeadline(time.Now().Add(eventWriteTimeout))
	_, _ = e.w.Write(append(b, '\n'))
}

func (e *eventWriter) exit(code int, msg string, result json.RawMessage) {
	e.send(Event{T: EventExit, Code: code, Error: msg, Result: result})
}

func (e *eventWriter) stream(kind string) io.Writer {
	return streamWriter{e: e, kind: kind}
}

type streamWriter struct {
	e    *eventWriter
	kind string
}

func (s streamWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		s.e.send(Event{T: s.kind, D: string(p)})
	}
	return len(p), nil
}
