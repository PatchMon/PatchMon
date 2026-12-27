package testnet

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) { os.Exit(Main(m)) }

func TestOnlyThisMachineAnswers(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	own := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}}
	for _, c := range []*http.Client{{Timeout: 5 * time.Second}, own} {
		resp, err := c.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp, err := c.Get("https://service.invalid/"); err == nil || !strings.Contains(err.Error(), "testnet: ") {
			t.Errorf("a name: %v %v", resp, err)
		}
	}
	if _, err := http.Get("http://192.0.2.1/"); err == nil || !strings.Contains(err.Error(), "testnet: ") {
		t.Errorf("another machine: %v", err)
	}
	if _, err := net.LookupTXT("service.invalid"); err == nil || !strings.Contains(err.Error(), "testnet: ") {
		t.Errorf("a TXT record: %v", err)
	}
}

type refuse struct{}

func (refuse) RoundTrip(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF }

func TestAStubEndsWithItsRestore(t *testing.T) {
	restore := Stub(refuse{})
	if _, err := http.Get("http://192.0.2.1/"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("stubbed: %v", err)
	}
	restore()
	if _, err := http.Get("http://192.0.2.1/"); err == nil || errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("restored: %v", err)
	}
}

func TestPinKeepsAnAddress(t *testing.T) {
	for _, u := range []string{"postgres://a:b@127.0.0.1:5432/x", "postgres://a:b@localhost/x", ""} {
		if got := Pin(u); got != u {
			t.Errorf("%s became %s", u, got)
		}
	}
}
