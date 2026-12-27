package pgtest

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestMain(m *testing.M) { os.Exit(Main(m)) }

// slowServer answers nothing on its first silent connections and passes later ones on to the test database.
func slowServer(t *testing.T, silent int64) (string, *atomic.Int64) {
	t.Helper()
	u, err := url.Parse(URL(t))
	if err != nil {
		t.Fatal(err)
	}
	to := u.Host
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	var seen atomic.Int64
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if seen.Add(1) <= silent {
				t.Cleanup(func() { _ = c.Close() })
				continue
			}
			go func() {
				defer func() { _ = c.Close() }()
				db, err := net.Dial("tcp", to)
				if err != nil {
					return
				}
				defer func() { _ = db.Close() }()
				go func() { _, _ = io.Copy(db, c) }()
				_, _ = io.Copy(c, db)
			}()
		}
	}()
	u.Host = l.Addr().String()
	return u.String(), &seen
}

func quick() *patience {
	return &patience{seconds: 1, busy: 2 * time.Second, refused: 100 * time.Millisecond, pause: 10 * time.Millisecond}
}

func TestABusyServerGetsAnotherTry(t *testing.T) {
	p := quick()
	p.busy = time.Minute
	at, _ := slowServer(t, 1)
	conn, err := p.conn(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close(t.Context())
	at, _ = slowServer(t, 1)
	d, err := p.pool(t.Context(), at, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
}

func TestAnOutageEndsOnceForAllTests(t *testing.T) {
	p := quick()
	at, seen := slowServer(t, 1000)
	_, err := p.pool(t.Context(), at, 1, 0)
	if err == nil || !strings.Contains(err.Error(), "the test database is not available") || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("no answer: %v", err)
	}
	tries := seen.Load()
	if _, again := p.conn(t.Context(), at); again != err || seen.Load() != tries || tries < 2 {
		t.Errorf("after %d tries, %d: %v", tries, seen.Load(), again)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	p = quick()
	p.busy = time.Hour
	if _, err := p.conn(t.Context(), "postgres://a:b@"+l.Addr().String()+"/x"); err == nil || !strings.Contains(err.Error(), "the test database is not available") {
		t.Errorf("nothing listens: %v", err)
	}
}

func TestARefusalOfTheServerIsNotTriedAgain(t *testing.T) {
	p := quick()
	p.busy = time.Hour
	at, seen := slowServer(t, 0)
	u, _ := url.Parse(at)
	u.Path = "/patchmon_test_not_there"
	_, err := p.conn(t.Context(), u.String())
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != "3D000" || seen.Load() != 1 || p.gone != nil {
		t.Errorf("%d tries, %v", seen.Load(), err)
	}
	if !passing(&pgconn.PgError{Code: "53300"}) {
		t.Error("too many connections must be tried again")
	}
}
