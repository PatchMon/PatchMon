package privileged

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// Runner executes privileged operations. Output is streamed to stdout and stderr.
type Runner interface {
	Run(ctx context.Context, req *Request, stdout, stderr io.Writer) (json.RawMessage, error)
}

// Grant carries what the host policy adds to a permitted request.
type Grant struct {
	SecurityOnly bool
	// PolicyPath is the policy file the helper checked; empty for an in-process request.
	PolicyPath string
	// CleanupRefusal and PurgeRefusal are why the helper's policy refuses the request's cleanup options
	// and its purge option, or empty.
	CleanupRefusal, PurgeRefusal string
}

// Handler performs one permitted request in the calling process.
type Handler func(ctx context.Context, req *Request, grant Grant, stdout, stderr io.Writer) (any, error)

// Local runs requests in this process. It is the transport for an agent that is root.
type Local struct {
	Handler Handler
	// Vet checks each request against the host policy before it runs; nil allows every request.
	Vet func(req *Request) (Grant, error)
}

// Run implements Runner.
func (l Local) Run(ctx context.Context, req *Request, stdout, stderr io.Writer) (json.RawMessage, error) {
	var grant Grant
	if l.Vet != nil {
		var err error
		if grant, err = l.Vet(req); err != nil {
			return nil, err
		}
	}
	res, err := l.Handler(ctx, req, grant, orDiscard(stdout), orDiscard(stderr))
	if err != nil {
		return nil, err
	}
	return marshalResult(res)
}

func marshalResult(res any) (json.RawMessage, error) {
	if res == nil {
		return nil, nil
	}
	b, err := json.Marshal(res)
	if err != nil {
		return nil, fmt.Errorf("encoding result: %w", err)
	}
	return b, nil
}

func orDiscard(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}

// RemoteError is a failure reported by the helper.
type RemoteError struct {
	Code int
	Msg  string
	// Reason is the reason code of a guest operation, or empty.
	Reason string
}

// ReasonCode returns the reason code the helper gave.
func (e *RemoteError) ReasonCode() string { return e.Reason }

func (e *RemoteError) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return fmt.Sprintf("privileged helper failed with exit code %d", e.Code)
}

// ErrUntrustedContent marks SCAP content the helper will not use until a signed update replaces it.
var ErrUntrustedContent = errors.New("untrusted SCAP content")

// ErrHelperDisconnected marks a helper connection that ended before the exit event arrived.
var ErrHelperDisconnected = errors.New("privileged helper closed the connection")

// ErrRebootCancelled marks a system.reboot stopped before its reboot command ran.
var ErrRebootCancelled = errors.New("reboot cancelled before it started")

// ErrRefusedByPolicy marks a request the host policy refused while the handler was running.
var ErrRefusedByPolicy = errors.New("refused by host policy")

// ErrHelperUnavailable wraps a failure to reach the helper socket.
var ErrHelperUnavailable = errors.New("privileged helper unavailable")

// Client sends requests to the helper over its Unix socket.
type Client struct {
	Path string
	// CancelGrace is how long to keep reading after a cancel while the helper stops the child. A patch has no limit:
	// the helper answers when the package manager has finished.
	CancelGrace time.Duration
}

// Run implements Runner. Cancelling ctx half-closes the socket and keeps reading the stopped child's output.
func (c Client) Run(ctx context.Context, req *Request, stdout, stderr io.Writer) (json.RawMessage, error) {
	stdout, stderr = orDiscard(stdout), orDiscard(stderr)
	path := c.Path
	if path == "" {
		path = SocketPath
	}
	grace := c.CancelGrace
	if grace <= 0 {
		grace = 2 * time.Minute
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("%w at %s: %w", ErrHelperUnavailable, path, err)
	}
	defer func() { _ = conn.Close() }()
	if err := WriteRequest(conn, req); err != nil {
		if remote := earlyExit(conn); remote != nil {
			return nil, remote
		}
		return nil, fmt.Errorf("sending %s to the privileged helper: %w", req.Op, err)
	}
	stop := context.AfterFunc(ctx, func() {
		if uc, ok := conn.(*net.UnixConn); ok {
			_ = uc.CloseWrite()
		}
		if req.Op != OpPkgPatch {
			_ = conn.SetReadDeadline(time.Now().Add(grace))
		}
	})
	defer stop()

	br := bufio.NewReaderSize(conn, 64<<10)
	for {
		line, err := readLine(br, maxEventLineLen)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("%w before %s finished: %w", ErrHelperDisconnected, req.Op, err)
		}
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil {
			return nil, fmt.Errorf("privileged helper sent a malformed event: %w", err)
		}
		switch ev.T {
		case EventOut:
			_, _ = io.WriteString(stdout, ev.D)
		case EventErr:
			_, _ = io.WriteString(stderr, ev.D)
		case EventExit:
			if ev.Code != 0 || ev.Error != "" {
				remote := &RemoteError{Code: ev.Code, Msg: ev.Error, Reason: ev.Reason}
				if ctx.Err() != nil {
					return nil, errors.Join(ctx.Err(), remote)
				}
				return nil, remote
			}
			return ev.Result, nil
		}
	}
}

// earlyExit returns the refusal a helper sent before closing on a request it never read, or nil.
func earlyExit(conn net.Conn) *RemoteError {
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := readLine(bufio.NewReader(conn), maxEventLineLen)
	if err != nil {
		return nil
	}
	var ev Event
	if json.Unmarshal(line, &ev) != nil || ev.T != EventExit || ev.Code == 0 {
		return nil
	}
	return &RemoteError{Code: ev.Code, Msg: ev.Error}
}

func readLine(br *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := br.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > limit {
			return nil, fmt.Errorf("event line exceeds %d bytes", limit)
		}
		if err == nil {
			return line, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
	}
}
