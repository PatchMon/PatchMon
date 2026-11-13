package client

import (
	"bytes"
	"errors"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

func TestTheTransportDropsIdleConnectionsBeforeTheServer(t *testing.T) {
	c := newTestClient(t, "http://127.0.0.1")
	tr, err := c.client.Transport()
	if err != nil {
		t.Fatal(err)
	}
	if tr.IdleConnTimeout != idleConnTimeout || idleConnTimeout >= 60*time.Second {
		t.Errorf("IdleConnTimeout %v", tr.IdleConnTimeout)
	}
}

func TestAFirstRetryAfterEOFIsNotAWarning(t *testing.T) {
	var buf bytes.Buffer
	l := logrus.New()
	l.SetOutput(&buf)
	l.SetLevel(logrus.InfoLevel)
	rl := retryLogger{l}
	eof := &url.Error{Op: "Post", URL: "https://server/api/v1/patching/runs/x/output", Err: io.EOF}

	rl.Warnf("%v, Attempt %v", eof, 1)
	if buf.Len() != 0 {
		t.Errorf("a first attempt that hit EOF is logged below info: %s", buf.String())
	}
	rl.Warnf("%v, Attempt %v", eof, 2)
	rl.Warnf("%v, Attempt %v", &url.Error{Op: "Post", URL: "u", Err: errors.New("connection refused")}, 1)
	rl.Warnf("something else %v", 1)
	if got := strings.Count(buf.String(), "level=warning"); got != 3 {
		t.Errorf("later attempts, other errors and other warnings stay warnings: %d\n%s", got, buf.String())
	}
}
