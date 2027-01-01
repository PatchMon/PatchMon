package license

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

// ReachState says whether this server can use the licence service.
type ReachState string

// Values of ReachState. The Licence page has a text for each.
const (
	ReachOK         ReachState = "reachable"
	ReachOff        ReachState = "off"
	ReachBadAddress ReachState = "bad_address"
	ReachNoAnswer   ReachState = "no_answer"
	ReachUntrusted  ReachState = "untrusted"
	ReachClock      ReachState = "clock"
	ReachFailing    ReachState = "failing"
)

const (
	reachTimeout    = 5 * time.Second
	reachOKFor      = time.Minute
	reachProblemFor = 10 * time.Second
	reachMaxBody    = 4 << 10
)

type reachResult struct {
	state ReachState
	at    time.Time
}

func (s *Service) platformRuns() bool {
	return s.cfg.AdminMode || s.cfg.MultiContext || s.registry != nil
}

// Reach reports whether this server can use the licence service. A check over the network is shared and kept for a short time.
func (s *Service) Reach(ctx context.Context) (ReachState, error) {
	if s.platformRuns() {
		return "", licenceManaged()
	}
	if err := s.guardMutation(ctx); err != nil {
		return "", err
	}
	switch {
	case !s.cfg.Online:
		return ReachOff, nil
	case !s.cfg.serverURLValid():
		return ReachBadAddress, nil
	}
	if state, ok := s.knownReach(); ok {
		return state, nil
	}
	state, _, _ := s.reachFlight.Do("", func() (any, error) {
		if state, ok := s.knownReach(); ok {
			return state, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.reachTimeout)
		defer cancel()
		state, err := s.client.reach(ctx)
		if err != nil {
			s.log.Info("the licence service could not be used", "state", state, "error", err)
		}
		s.mu.Lock()
		s.reached = &reachResult{state: state, at: s.now()}
		s.mu.Unlock()
		return state, nil
	})
	return state.(ReachState), nil
}

func (s *Service) knownReach() (ReachState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reached == nil {
		return "", false
	}
	keep := reachProblemFor
	if s.reached.state == ReachOK {
		keep = reachOKFor
	}
	age := s.now().Sub(s.reached.at)
	return s.reached.state, age >= 0 && age < keep
}

func (c *client) reach(ctx context.Context) (ReachState, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.ServerURL+"/v1/health", nil)
	if err != nil {
		return ReachNoAnswer, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PatchMon/"+c.cfg.ProductVersion)
	resp, err := c.http.Do(req)
	if err != nil {
		var invalid x509.CertificateInvalidError
		if errors.As(err, &invalid) && invalid.Reason == x509.Expired {
			return ReachClock, err
		}
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return ReachUntrusted, err
		}
		return ReachNoAnswer, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 500 {
		return ReachFailing, errors.New("status " + strconv.Itoa(resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, reachMaxBody))
	if err != nil {
		return ReachNoAnswer, err
	}
	var body struct {
		Status any    `json:"status"`
		Code   string `json:"code"`
	}
	if json.Unmarshal(raw, &body) != nil || (body.Status != "ok" && body.Code == "") {
		return ReachNoAnswer, errors.New("the answer is not from a licence service, status " + strconv.Itoa(resp.StatusCode))
	}
	return ReachOK, nil
}

// ServiceAddress is one address this server needs to reach.
type ServiceAddress struct {
	Scheme string `json:"scheme"`
	Host   string `json:"host"`
	Port   string `json:"port"`
}

// StatusServices names the services this server needs: one for the licence, one for CVE scanning.
type StatusServices struct {
	Licence *ServiceAddress `json:"licence"`
	CVE     *ServiceAddress `json:"cve"`
}

func serviceAddress(raw string) *ServiceAddress {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[u.Scheme]
	}
	return &ServiceAddress{Scheme: u.Scheme, Host: u.Hostname(), Port: port}
}

func (c Config) services() *StatusServices {
	licence := c.ServerURL
	if !c.serverURLValid() {
		licence = DefaultServerURL
	}
	out := &StatusServices{Licence: serviceAddress(licence)}
	if cve := registeredCVEService(); cve != nil {
		out.CVE = serviceAddress(cve())
	}
	return out
}

// offlineFiles reports whether this build holds a key that can verify offline licence files.
func offlineFiles(kr licfmt.Keyring) bool {
	for _, k := range kr {
		if k.Class == licfmt.ClassOffline || k.Class == licfmt.ClassDev {
			return true
		}
	}
	return false
}
